package operatorevent

import (
	"terraform-provider-hookdeck/internal/provider/shared"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func resourceSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "A destination for the operator events of an Outpost project, such as `alert.destination.disabled` or " +
			"`alert.attempt.exhausted_retries`. Works with the project's own API key or with an organization API key. " +
			"Creating, updating or deleting a destination updates the project's operator event " +
			"configuration, which restarts the project's Outpost when the topics of its enabled destinations change. " +
			"See [Operator events](https://hookdeck.com/docs/outpost/features/operator-events).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				Description:   "ID of the destination.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": shared.ProjectIDResourceAttribute(),
			"type": schema.StringAttribute{
				Required:      true,
				Description:   "Type of the destination, for example `webhook`. Changing it replaces the destination.",
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"topics": schema.SetAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "Operator event topics the destination receives. `[\"*\"]` subscribes to every topic, including topics added later.",
				Validators:  []validator.Set{setvalidator.SizeAtLeast(1)},
			},
			"config": schema.MapAttribute{
				Required:    true,
				ElementType: types.StringType,
				Description: "Configuration of the destination, as the API takes it for the type (for `webhook`: `url`, and optionally `custom_headers` as a JSON object string). Removing a key removes it from the destination.",
			},
			"credentials": schema.MapAttribute{
				Optional:    true,
				Computed:    true,
				Sensitive:   true,
				ElementType: types.StringType,
				Description: "Credentials of the destination, as the API takes and returns them for the type (for `webhook`: `secret`, the signing secret, " +
					"generated when not set, and optionally `custom_headers`, headers with secret values as a JSON object string). State holds every credential the API returns, so the generated `secret` can be read from it. " +
					"Only the keys you set are managed. Hookdeck masks some values on read, so state keeps the value you applied for every key you set, and a change made outside Terraform to one of them does not show in the plan. " +
					"Removing a key removes it from the destination. Leaving `credentials` out keeps them as they are.",
				PlanModifiers: []planmodifier.Map{credentialsPlanModifier{}},
			},
			"disabled_at": schema.StringAttribute{
				Computed:    true,
				Description: "Date the destination was disabled, or null.",
			},
			"target": schema.StringAttribute{
				Computed:    true,
				Description: "Where the destination delivers, as the API describes it (for `webhook`, the URL).",
			},
			"created_at": schema.StringAttribute{
				Computed:      true,
				Description:   "Date the destination was created.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"updated_at": schema.StringAttribute{
				Computed:    true,
				Description: "Date the destination was last updated.",
			},
		},
	}
}
