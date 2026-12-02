package operatorevent

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type model struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	Type        types.String `tfsdk:"type"`
	Topics      types.Set    `tfsdk:"topics"`
	Config      types.Map    `tfsdk:"config"`
	Credentials types.Map    `tfsdk:"credentials"`
	DisabledAt  types.String `tfsdk:"disabled_at"`
	Target      types.String `tfsdk:"target"`
	CreatedAt   types.String `tfsdk:"created_at"`
	UpdatedAt   types.String `tfsdk:"updated_at"`
}

// topics returns the planned topics, sorted.
func (m *model) topics(ctx context.Context) ([]string, diag.Diagnostics) {
	var topics []string
	diags := m.Topics.ElementsAs(ctx, &topics, false)
	sort.Strings(topics)
	return topics, diags
}

func (m *model) config(ctx context.Context) (map[string]string, diag.Diagnostics) {
	config := map[string]string{}
	diags := m.Config.ElementsAs(ctx, &config, false)
	return config, diags
}

// fill sets the model from an API response.
func (m *model) fill(ctx context.Context, d *destination) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(d.ID)
	if d.TenantID != "" {
		m.ProjectID = types.StringValue(d.TenantID)
	}
	m.Type = types.StringValue(d.Type)

	topics := d.Topics
	if topics == nil {
		topics = []string{}
	}
	var setDiags diag.Diagnostics
	m.Topics, setDiags = types.SetValueFrom(ctx, types.StringType, topics)
	diags.Append(setDiags...)

	config := d.Config
	if config == nil {
		config = map[string]string{}
	}
	m.Config, setDiags = types.MapValueFrom(ctx, types.StringType, config)
	diags.Append(setDiags...)

	credentials := d.Credentials
	if credentials == nil {
		credentials = map[string]string{}
	}
	m.Credentials, setDiags = types.MapValueFrom(ctx, types.StringType, credentials)
	diags.Append(setDiags...)

	if d.DisabledAt != nil {
		m.DisabledAt = types.StringValue(*d.DisabledAt)
	} else {
		m.DisabledAt = types.StringNull()
	}
	m.Target = types.StringValue(d.Target)
	m.CreatedAt = types.StringValue(d.CreatedAt)
	m.UpdatedAt = types.StringValue(d.UpdatedAt)
	return diags
}
