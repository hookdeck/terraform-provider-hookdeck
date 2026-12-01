package project

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const configMigrationHint = "Manage the configuration with the hookdeck_outpost_config resource instead. To move it without changing any value, remove config and sensitive_config from this resource and add a hookdeck_outpost_config resource with the same keys in the same apply. See https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs/guides/outpost."

func outpostSchemaAttributes() map[string]schema.Attribute {
	attributes := schemaAttributes(outpost)
	attributes["config"] = schema.MapAttribute{
		Optional:           true,
		ElementType:        types.StringType,
		Description:        "Deprecated: use the `hookdeck_outpost_config` resource. Outpost configuration to manage, keyed by Outpost environment variable name (for example `TOPICS` or `RETRY_INTERVAL_SECONDS`). Only the keys set here and in `sensitive_config` are managed and tracked; other keys keep their value. Removing a key restores its default; removing `config` altogether leaves its keys' values as they are. A key goes in `config` or in `sensitive_config`, not both.",
		DeprecationMessage: "config is deprecated and will be removed in 3.3.0. " + configMigrationHint,
	}
	attributes["sensitive_config"] = schema.MapAttribute{
		Optional:           true,
		Sensitive:          true,
		ElementType:        types.StringType,
		Description:        "Deprecated: use the `hookdeck_outpost_config` resource. The same as `config`, marked sensitive: Terraform hides the values in plan output. Any key can go in either map, so put the values you want hidden here. Values are stored in the Terraform state.",
		DeprecationMessage: "sensitive_config is deprecated and will be removed in 3.3.0. " + configMigrationHint,
	}
	return attributes
}

func outpostTimeoutsBlock(ctx context.Context) schema.Block {
	return timeouts.Block(ctx, timeouts.Opts{Create: true, Update: true, Delete: true})
}
