---
page_title: "Using Hookdeck with Pulumi"
description: "Manage Hookdeck Event Gateway and Outpost resources from a Pulumi program with the Hookdeck Terraform provider"
---

# Using Hookdeck with Pulumi

Pulumi can use the Hookdeck Terraform provider directly. The Pulumi CLI downloads the provider and generates an SDK for your program's language, with [Any Terraform Provider](https://www.pulumi.com/registry/packages/terraform-provider/). There is no separate Hookdeck package to install from npm or PyPI.

Every resource and data source of the provider is available. Their reference is the [Terraform provider documentation](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs): each resource and data source has a page there, with its attributes and examples in Terraform syntax. This guide covers how to read that reference from Pulumi and what behaves differently.

## Add the provider to a project

In a Pulumi project, with Pulumi CLI 3.147.0 or later, run:

```shell
pulumi package add terraform-provider hookdeck/hookdeck 3.1.0
```

This generates the SDK in `sdks/hookdeck`, adds it to the project's dependencies, and records the provider and its version in `Pulumi.yaml`:

```yaml
packages:
  hookdeck:
    source: terraform-provider
    version: 1.5.1
    parameters:
      - hookdeck/hookdeck
      - 3.1.0
```

`version` is the version of Pulumi's bridge. The last parameter is the version of the Hookdeck provider. Always give one: without it the command takes the latest release, including a new major version.

The SDK is generated code. Pulumi's guidance for [local SDKs](https://www.pulumi.com/docs/iac/guides/building-extending/packages/local-sdks/) is to leave `sdks/` out of version control and run `pulumi install` after cloning the project, which generates it again from `Pulumi.yaml`.

To upgrade, run the command again with the new version. Read the [changelog](https://github.com/hookdeck/terraform-provider-hookdeck/blob/main/CHANGELOG.md) first, as you would for any provider upgrade.

## Configure the provider

Set the API key as a secret in the [stack configuration](https://www.pulumi.com/docs/iac/concepts/config/), or in the `HOOKDECK_API_KEY` environment variable:

```shell
pulumi config set hookdeck:apiKey --secret
```

The key is a project API key or an organization API key. [API Keys](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs#api-keys) lists the scopes each resource needs, and [Projects](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs#projects) explains how a resource gets its project with each kind of key. The provider settings have the same names in camel case: `hookdeck:projectId` for `project_id`, and so on.

## Example

A source, a destination, and a connection between them with rules, in TypeScript:

```typescript
import * as hookdeck from "@pulumi/hookdeck";

const source = new hookdeck.GatewaySource("orders", {
    name: "orders",
    type: "HTTP",
});

const destination = new hookdeck.GatewayDestination("api", {
    name: "api",
    type: "HTTP",
    config: JSON.stringify({ url: "https://api.example.com/webhooks" }),
});

const connection = new hookdeck.GatewayConnection("orders-to-api", {
    name: "orders-to-api",
    sourceId: source.id,
    destinationId: destination.id,
    rules: [
        { filterRule: { body: { json: JSON.stringify({ type: "order.created" }) } } },
        { retryRule: { strategy: "exponential", count: 5, interval: 3600000 } },
    ],
});

export const sourceUrl = source.url;
```

## Names

Resource and attribute names follow from the Terraform names. A resource drops the `hookdeck_` prefix and is written in Pascal case. Attributes are in camel case in TypeScript, Go, C#, Java and YAML, and in snake case in Python.

| Terraform | Pulumi |
|---|---|
| `hookdeck_gateway_source` | `hookdeck.GatewaySource` |
| `hookdeck_gateway_source_auth` | `hookdeck.GatewaySourceAuth` |
| `hookdeck_gateway_destination` | `hookdeck.GatewayDestination` |
| `hookdeck_gateway_connection` | `hookdeck.GatewayConnection` |
| `hookdeck_gateway_transformation` | `hookdeck.GatewayTransformation` |
| `hookdeck_gateway_project` | `hookdeck.GatewayProject` |
| `hookdeck_outpost_project` | `hookdeck.OutpostProject` |
| `hookdeck_webhook_registration` | `hookdeck.WebhookRegistration` |
| `data "hookdeck_gateway_source"` | `hookdeck.getGatewaySource` (`get_gateway_source` in Python) |

The SDK also has `Source`, `Destination`, `Connection`, `Transformation` and `SourceAuth`. These are the deprecated names from version 2 of the provider and will be removed in version 4. Use the `Gateway` names in new programs.

The generated SDK carries the description of each attribute. For what each resource does, its examples and the guides, use the [Terraform provider documentation](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs) and read the names as above. Error messages from the provider also use the Terraform names.

## Differences from Terraform

### Always set `name`

`name` is optional in the generated SDK. When you leave it out, Pulumi [auto-names](https://www.pulumi.com/docs/iac/concepts/resources/names/#autonaming) the resource after its logical name with a random suffix, such as `orders-5fda10f`. Set `name` to get the name you chose.

### JSON attributes

`config` on a source or destination, `auth` on a source auth, `env` on a transformation and `json` in a filter rule are JSON strings. Build them with `JSON.stringify`, `json.dumps` or `pulumi.jsonStringify`, where the Terraform examples use `jsonencode`.

`config`, `auth` and `env` are [secrets](https://www.pulumi.com/docs/iac/concepts/secrets/). Pulumi encrypts them in the state and shows a change as `[secret]` in the preview. [Source and destination config](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs/guides/config) explains which keys of `config` are compared with Hookdeck.

### Values read by a data source are not secret

Pulumi does not mark the result of a data source as secret. `getOutpostProject` returns the whole configuration of an Outpost project, which can include credentials, and `getGatewaySource` and `getGatewayDestination` return `config`. Wrap a value in `pulumi.secret` before you export it or pass it to another resource:

```typescript
const project = hookdeck.getOutpostProjectOutput({ name: "customer-deliveries" });

export const outpostConfig = pulumi.secret(project.config);
```

### Import

[`pulumi import`](https://www.pulumi.com/docs/iac/guides/migration/import/) takes the Pulumi type and the same ID as `terraform import`:

```shell
pulumi import hookdeck:index/gatewaySource:GatewaySource orders src_xxxxxxxxxxxx
```

With an organization API key and no provider `projectId`, the ID is `<project_id>/<id>`. The command prints the code to add to your program. That code holds the whole `config` of the resource as one string, including any credentials in it. You can replace it with the keys you want to manage.
