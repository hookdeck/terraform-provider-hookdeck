package operatorevent

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"terraform-provider-hookdeck/internal/provider/shared"
	"terraform-provider-hookdeck/internal/sdkclient"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &destinationResource{}
	_ resource.ResourceWithConfigure   = &destinationResource{}
	_ resource.ResourceWithImportState = &destinationResource{}
	_ resource.ResourceWithModifyPlan  = &destinationResource{}
)

// NewDestinationResource returns the hookdeck_outpost_operator_event_destination
// resource.
func NewDestinationResource() resource.Resource {
	return &destinationResource{
		ProjectScopedResource: shared.ProjectScopedResource{ListPath: destinationsPath},
	}
}

type destinationResource struct {
	shared.ProjectScopedResource
}

func (r *destinationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_outpost_operator_event_destination"
}

func (r *destinationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = resourceSchema()
}

// Configure sends every request, the project checks included, to the Outpost
// API host.
func (r *destinationResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, diags := shared.ClientFromProviderData(req.ProviderData)
	resp.Diagnostics.Append(diags...)
	if diags.HasError() {
		return
	}
	r.ProjectScopedResource.Configure(ctx, resource.ConfigureRequest{ProviderData: client.Outpost()}, resp)
}

// ModifyPlan checks the project, then keeps state when only computed values
// differ, so a configuration that matches plans no update.
func (r *destinationResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	r.ProjectScopedResource.ModifyPlan(ctx, req, resp)
	if resp.Diagnostics.HasError() || len(resp.RequiresReplace) > 0 {
		return
	}
	resp.Diagnostics.Append(shared.KeepUnchangedPlan(ctx, req.State, &resp.Plan)...)
}

func (r *destinationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	var configuredCredentials types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credentials"), &configuredCredentials)...)
	if resp.Diagnostics.HasError() {
		return
	}
	client, ok := r.ClientForCreate(data.ProjectID, &resp.Diagnostics)
	if !ok {
		return
	}
	api := *client

	topics, diags := data.topics(ctx)
	resp.Diagnostics.Append(diags...)
	config, diags := data.config(ctx)
	resp.Diagnostics.Append(diags...)
	credentials, known := stringMap(configuredCredentials)
	if !known {
		resp.Diagnostics.AddAttributeError(path.Root("credentials"), "Unknown credentials", "credentials must be known when the destination is created.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	created, err := createDestination(ctx, api, createBody{
		Type:        data.Type.ValueString(),
		Topics:      topics,
		Config:      config,
		Credentials: credentials,
	})
	if err != nil {
		detail := err.Error()
		if sdkclient.IsCode(err, http.StatusConflict, codeConfigLocked) {
			detail = "Hookdeck may have created the destination before it failed to update the project's operator event configuration. " +
				"Check the project's operator event destinations, and delete or import the destination before applying again.\n\n" + detail
		}
		resp.Diagnostics.AddError("Error creating operator event destination", detail)
		return
	}
	// The destination exists from here: keep it in state even if a later step
	// fails, so Terraform marks it tainted and replaces it on the next apply.
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, credentialKeysPrivateKey, mustKeys(credentials))...)
	saved := data
	resp.Diagnostics.Append(saved.fill(ctx, created)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	if resp.Diagnostics.HasError() {
		return
	}

	r.refresh(ctx, api, created.ID, data.Credentials, &resp.State, &resp.Diagnostics)
}

func (r *destinationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	client, ok := r.ClientForState(data.ProjectID.ValueString(), &resp.Diagnostics)
	if !ok {
		return
	}
	live, err := getDestination(ctx, *client, data.ID.ValueString())
	if sdkclient.IsGone(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading operator event destination", err.Error())
		return
	}
	managed, _, diags := managedCredentialKeys(ctx, req.Private)
	resp.Diagnostics.Append(diags...)
	prior := data.Credentials
	resp.Diagnostics.Append(data.fill(ctx, live)...)
	data.Credentials = keepManaged(prior, data.Credentials, managed)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *destinationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	var configuredCredentials types.Map
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credentials"), &configuredCredentials)...)
	if resp.Diagnostics.HasError() {
		return
	}
	client, ok := r.ClientForState(state.ProjectID.ValueString(), &resp.Diagnostics)
	if !ok {
		return
	}
	api := *client
	id := state.ID.ValueString()

	body, diags := updateFor(ctx, plan, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Configured credentials planned differently from state are a change the
	// plan modifier found: send the configured keys and remove those no
	// longer configured. Otherwise the configuration matches, or leaves
	// credentials alone.
	var configured map[string]string
	if !configuredCredentials.IsNull() && !plan.Credentials.Equal(state.Credentials) {
		var known bool
		configured, known = stringMap(configuredCredentials)
		if !known {
			resp.Diagnostics.AddAttributeError(path.Root("credentials"), "Unknown credentials", "credentials must be known when they change.")
			return
		}
		managed, recorded, diags := managedCredentialKeys(ctx, req.Private)
		resp.Diagnostics.Append(diags...)
		if !recorded {
			managed = nil
		}
		stored, _ := stringMap(state.Credentials)
		body.Credentials = credentialsPatch(configured, managed, stored)
	}

	if !body.empty() {
		if err := updateDestination(ctx, api, id, body); err != nil {
			resp.Diagnostics.AddError("Error updating operator event destination", err.Error())
			return
		}
	}
	if configured != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, credentialKeysPrivateKey, mustKeys(configured))...)
	} else if configuredCredentials.IsNull() {
		// Credentials left out of the configuration are no longer managed.
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, credentialKeysPrivateKey, mustKeys(nil))...)
	}
	r.refresh(ctx, api, id, plan.Credentials, &resp.State, &resp.Diagnostics)
}

func (r *destinationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data model
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	client, ok := r.ClientForState(data.ProjectID.ValueString(), &resp.Diagnostics)
	if !ok {
		return
	}
	if err := deleteDestination(ctx, *client, data.ID.ValueString()); err != nil {
		resp.Diagnostics.AddError("Error deleting operator event destination", err.Error())
	}
}

func (r *destinationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	r.ImportProjectState(ctx, "id", req, resp)
}

// refresh reads the destination back after a write, so state holds what a
// later read returns. Credentials planned as a known value keep it: Terraform
// requires the planned value after the apply (see credentialsPlanModifier).
func (r *destinationResource) refresh(ctx context.Context, api sdkclient.Client, id string, planned types.Map, state interface {
	Get(context.Context, any) diag.Diagnostics
	Set(context.Context, any) diag.Diagnostics
}, diags *diag.Diagnostics) {
	live, err := getDestination(ctx, api, id)
	if err != nil {
		diags.AddError("Error reading operator event destination", err.Error())
		return
	}
	var data model
	diags.Append(state.Get(ctx, &data)...)
	diags.Append(data.fill(ctx, live)...)
	if diags.HasError() {
		return
	}
	if !planned.IsUnknown() && !planned.IsNull() {
		data.Credentials = planned
	}
	diags.Append(state.Set(ctx, &data)...)
}

// updateFor returns the PATCH body that takes the destination from state to
// the plan, for everything but credentials.
func updateFor(ctx context.Context, plan, state model) (updateBody, diag.Diagnostics) {
	var body updateBody
	var diags diag.Diagnostics

	if !plan.Topics.Equal(state.Topics) {
		topics, d := plan.topics(ctx)
		diags.Append(d...)
		body.Topics = topics
	}

	if !plan.Config.Equal(state.Config) {
		desired, d := plan.config(ctx)
		diags.Append(d...)
		current, d := state.config(ctx)
		diags.Append(d...)
		patch := map[string]*string{}
		for k, v := range desired {
			if old, ok := current[k]; !ok || old != v {
				patch[k] = &v
			}
		}
		for k := range current {
			if _, keep := desired[k]; !keep {
				patch[k] = nil
			}
		}
		if len(patch) > 0 {
			body.Config = patch
		}
	}

	return body, diags
}

func (b updateBody) empty() bool {
	return b.Topics == nil && b.Config == nil && b.Credentials == nil
}

func mustKeys(m map[string]string) []byte {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	raw, _ := json.Marshal(keys)
	return raw
}
