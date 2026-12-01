package project

import (
	"context"
	"net/http"

	"terraform-provider-hookdeck/internal/provider/shared"
	"terraform-provider-hookdeck/internal/sdkclient"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &outpostConfigResource{}
	_ resource.ResourceWithConfigure      = &outpostConfigResource{}
	_ resource.ResourceWithImportState    = &outpostConfigResource{}
	_ resource.ResourceWithModifyPlan     = &outpostConfigResource{}
	_ resource.ResourceWithValidateConfig = &outpostConfigResource{}
)

const configKeyHint = "Check that the API key can access the project: the project's own API key, or an organization API key with access to it."

// NewOutpostConfigResource returns the hookdeck_outpost_config resource.
func NewOutpostConfigResource() resource.Resource {
	return &outpostConfigResource{}
}

type outpostConfigResource struct {
	client sdkclient.Client
}

func (r *outpostConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_outpost_config"
}

func (r *outpostConfigResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Configuration of an existing Outpost project. Works with the project's own API key or with an organization API key. Only the keys you set are managed. Deleting the resource returns them to their defaults.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "ID of the project, the same as `project_id`.",
			},
			"project_id": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "ID of the Outpost project. With a project API key or a provider `project_id`, that project is used and this can be omitted. With an organization API key and no provider `project_id`, it is required. Changing it replaces the resource: the keys return to their defaults in the old project and are set in the new one.",
				Validators:  []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"config": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Outpost configuration to manage, keyed by Outpost environment variable name (for example `TOPICS` or `RETRY_INTERVAL_SECONDS`). Only the keys set here and in `sensitive_config` are managed; other keys keep their value. Removing a key restores its default. A key goes in `config` or in `sensitive_config`, not both.",
			},
			"sensitive_config": schema.MapAttribute{
				Optional:    true,
				Sensitive:   true,
				ElementType: types.StringType,
				Description: "The same as `config`, marked sensitive: Terraform hides the values in plan output. Any key can go in either map, so put the values you want hidden here. Values are stored in the Terraform state.",
			},
		},
	}
}

func (r *outpostConfigResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, diags := shared.ClientFromProviderData(req.ProviderData)
	resp.Diagnostics.Append(diags...)
	r.client = client
}

func (r *outpostConfigResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	resp.Diagnostics.Append(validateConfigMaps(ctx, req.Config)...)
}

func (r *outpostConfigResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var configured, stored types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("project_id"), &configured)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("project_id"), &stored)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if configured.IsUnknown() {
		if !stored.IsNull() {
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root("project_id"))
		}
		return
	}
	target, err := r.planProject(configured.ValueString(), stored.ValueString())
	if err != nil {
		resp.Diagnostics.Append(err...)
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("project_id"), target)...)
	if stored.IsNull() || target == stored.ValueString() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("id"), target)...)
		return
	}
	if _, err := getConfig(ctx, r.api(target)); err != nil && !sdkclient.IsCode(err, http.StatusConflict, codeNotProvisioned) {
		resp.Diagnostics.AddAttributeError(path.Root("project_id"), "Error reading Outpost configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("id"), types.StringUnknown())...)
	resp.RequiresReplace = append(resp.RequiresReplace, path.Root("project_id"))
}

func (r *outpostConfigResource) planProject(configured, stored string) (string, diag.Diagnostics) {
	target, _, err := r.client.Scope.Plan(configured, stored)
	if err != nil {
		return "", shared.ProjectDiagnostics(err)
	}
	if target == "" {
		var diags diag.Diagnostics
		diags.AddAttributeError(path.Root("project_id"), "Missing project_id",
			"The provider could not tell which project the API key belongs to. Set project_id here or on the provider.")
		return "", diags
	}
	return target, nil
}

func (r *outpostConfigResource) api(projectID string) sdkclient.Client {
	return r.client.Outpost().WithProject(projectID, configKeyHint)
}

func (r *outpostConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data outpostConfigModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, diags := r.planProject(data.ProjectID.ValueString(), "")
	resp.Diagnostics.Append(diags...)
	desired, diags := data.managed(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	live, ok := r.apply(ctx, projectID, desired, nil, &resp.Diagnostics)
	if !ok {
		return
	}
	data.ID = types.StringValue(projectID)
	data.ProjectID = types.StringValue(projectID)
	resp.Diagnostics.Append(data.setManaged(ctx, refreshManaged(desired, live))...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *outpostConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data outpostConfigModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID := data.ProjectID.ValueString()
	if err := r.client.Scope.Reach(projectID); err != nil {
		resp.Diagnostics.Append(shared.ProjectDiagnostics(err)...)
		return
	}
	live, err := getConfig(ctx, r.api(projectID))
	switch {
	case sdkclient.IsProjectGone(err):
		resp.State.RemoveResource(ctx)
		return
	case sdkclient.IsCode(err, http.StatusConflict, codeNotProvisioned):
		resp.Diagnostics.AddWarning("Outpost project is not ready",
			"The project is not provisioned yet, so its configuration could not be read. The configuration in state is kept as it is.")
		return
	case err != nil:
		resp.Diagnostics.AddError("Error reading Outpost configuration", err.Error())
		return
	}
	managed, diags := data.managed(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(data.setManaged(ctx, refreshManaged(managed, live))...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *outpostConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, prior outpostConfigModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	desired, diags := data.managed(ctx)
	resp.Diagnostics.Append(diags...)
	before, diags := prior.managed(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID := prior.ProjectID.ValueString()
	if err := r.client.Scope.Reach(projectID); err != nil {
		resp.Diagnostics.Append(shared.ProjectDiagnostics(err)...)
		return
	}
	live, ok := r.apply(ctx, projectID, desired, before, &resp.Diagnostics)
	if !ok {
		return
	}
	data.ID = prior.ID
	data.ProjectID = prior.ProjectID
	resp.Diagnostics.Append(data.setManaged(ctx, refreshManaged(desired, live))...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *outpostConfigResource) apply(ctx context.Context, projectID string, desired, before map[string]string, diags *diag.Diagnostics) (map[string]*string, bool) {
	api := r.api(projectID)
	live, err := getConfig(ctx, api)
	if sdkclient.IsCode(err, http.StatusConflict, codeNotProvisioned) {
		diags.AddError("Outpost project is not ready", "Project "+projectID+" is still being provisioned, so its configuration cannot be set. Try again in a few minutes.")
		return nil, false
	}
	if err != nil {
		diags.AddError("Error reading Outpost configuration", err.Error())
		return nil, false
	}
	if patch := planPatch(desired, before, live); len(patch) > 0 {
		if live, err = patchConfig(ctx, api, patch); err != nil {
			diags.AddError("Error configuring Outpost project", err.Error())
			return nil, false
		}
	}
	return live, true
}

func (r *outpostConfigResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data outpostConfigModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	managed, diags := data.managed(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() || len(managed) == 0 {
		return
	}
	projectID := data.ProjectID.ValueString()
	if err := r.client.Scope.Reach(projectID); err != nil {
		resp.Diagnostics.Append(shared.ProjectDiagnostics(err)...)
		return
	}
	api := r.api(projectID)
	live, err := getConfig(ctx, api)
	switch {
	case sdkclient.IsProjectGone(err):
		return
	case sdkclient.IsCode(err, http.StatusConflict, codeNotProvisioned):
		resp.Diagnostics.AddError("Outpost project is not ready", "Project "+projectID+" is still being provisioned, so its configuration cannot be reset. Try again in a few minutes.")
		return
	case err != nil:
		resp.Diagnostics.AddError("Error reading Outpost configuration", err.Error())
		return
	}
	if patch := planPatch(nil, managed, live); len(patch) > 0 {
		if _, err := patchConfig(ctx, api, patch); err != nil && !sdkclient.IsProjectGone(err) {
			resp.Diagnostics.AddError("Error resetting Outpost configuration", err.Error())
		}
	}
}

func (r *outpostConfigResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	projectID, diags := r.planProject(req.ID, "")
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
}
