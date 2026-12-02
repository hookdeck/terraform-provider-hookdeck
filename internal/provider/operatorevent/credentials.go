package operatorevent

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// credentialKeysPrivateKey records the credential keys the configuration
// sets. State holds every credential the API returns, including a generated
// signing secret, so without the record a key removed from the configuration
// could not be told apart from one the API added.
//
// The values of recorded keys are never compared with the API: it masks some
// of them on read (the values of secret headers), so state keeps the value
// last applied.
const credentialKeysPrivateKey = "credential_keys"

type privateGetter interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}

// managedCredentialKeys returns the recorded keys. recorded is false when
// nothing is recorded: an imported destination not yet applied.
func managedCredentialKeys(ctx context.Context, p privateGetter) (keys []string, recorded bool, diags diag.Diagnostics) {
	if p == nil {
		return nil, false, nil
	}
	raw, diags := p.GetKey(ctx, credentialKeysPrivateKey)
	if diags.HasError() || len(raw) == 0 {
		return nil, false, diags
	}
	if err := json.Unmarshal(raw, &keys); err != nil {
		return nil, false, diags
	}
	return keys, true, diags
}

// credentialsPatch returns the merge patch that takes the destination's
// credentials to the configured ones: every configured key with its value,
// and null for a key set earlier and no longer configured. Keys the API added
// are left alone. nil means nothing to send.
func credentialsPatch(configured map[string]string, managed []string, live map[string]string) map[string]*string {
	patch := map[string]*string{}
	for k, v := range configured {
		if current, ok := live[k]; !ok || current != v {
			patch[k] = &v
		}
	}
	for _, k := range managed {
		if _, keep := configured[k]; keep {
			continue
		}
		if _, ok := live[k]; ok {
			patch[k] = nil
		}
	}
	if len(patch) == 0 {
		return nil
	}
	return patch
}

// credentialsPlanModifier plans credentials. The attribute is Optional and
// Computed: state holds everything the API returns, the configuration only
// the keys the user sets. The plan keeps state when every configured key
// holds its value and no recorded key was removed. Otherwise it plans the
// configuration: Terraform takes no other value for a configured attribute,
// so after the apply state holds the configured keys only, and the next read
// adds the ones the API keeps on its own (a generated signing secret).
// Credentials left out of the configuration keep their value.
type credentialsPlanModifier struct{}

func (credentialsPlanModifier) Description(context.Context) string {
	return "Compares the configured credential keys with the credentials the API returns."
}

func (m credentialsPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (credentialsPlanModifier) PlanModifyMap(ctx context.Context, req planmodifier.MapRequest, resp *planmodifier.MapResponse) {
	if req.State.Raw.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if req.ConfigValue.IsNull() {
		resp.PlanValue = req.StateValue
		return
	}
	managed, recorded, diags := managedCredentialKeys(ctx, req.Private)
	resp.Diagnostics.Append(diags...)
	configured, ok := stringMap(req.ConfigValue)
	if !ok {
		return
	}
	stored, _ := stringMap(req.StateValue)
	if !recorded {
		// Imported: what the user manages is not known yet. A configuration
		// that matches plans nothing; the next apply that changes credentials
		// records the keys.
		managed = nil
		for k := range configured {
			managed = append(managed, k)
		}
	}
	if !sameKeys(managed, configured) || credentialsPatch(configured, managed, stored) != nil {
		resp.PlanValue = req.ConfigValue
		return
	}
	resp.PlanValue = req.StateValue
}

// keepManaged returns the credentials read from the API with each managed key
// holding its value from prior state.
func keepManaged(prior, live types.Map, managed []string) types.Map {
	if len(managed) == 0 || prior.IsNull() || prior.IsUnknown() || live.IsUnknown() {
		return live
	}
	elements := map[string]attr.Value{}
	for k, v := range live.Elements() {
		elements[k] = v
	}
	before := prior.Elements()
	for _, k := range managed {
		if v, ok := before[k]; ok {
			elements[k] = v
		}
	}
	return types.MapValueMust(types.StringType, elements)
}

func sameKeys(keys []string, m map[string]string) bool {
	if len(keys) != len(m) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

// stringMap returns the values of a known map of strings. ok is false when
// the map or one of its values is unknown.
func stringMap(v types.Map) (map[string]string, bool) {
	if v.IsUnknown() {
		return nil, false
	}
	out := map[string]string{}
	if v.IsNull() {
		return out, true
	}
	for k, e := range v.Elements() {
		s, isString := e.(types.String)
		if !isString || s.IsUnknown() {
			return nil, false
		}
		out[k] = s.ValueString()
	}
	return out, true
}
