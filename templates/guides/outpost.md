---
page_title: "Managing Outpost with Terraform"
description: "Create and configure Hookdeck Outpost projects with the Hookdeck Terraform provider"
---

# Managing Outpost with Terraform

The `hookdeck_outpost_project` resource creates an [Outpost](https://hookdeck.com/docs/outpost) project. The `hookdeck_outpost_config` resource manages its configuration: topics, retry behavior, portal branding, observability and the other [Outpost settings](https://hookdeck.com/docs/outpost/self-hosting/configuration). That reference also covers self-hosted deployments: some of the settings it lists are managed by Hookdeck, and Hookdeck rejects them when they are set on a project. The `hookdeck_outpost_project` data source reads a project and its whole configuration. The `hookdeck_outpost_operator_event_destination` resource sends the project's [operator events](https://hookdeck.com/docs/outpost/features/operator-events) to your own endpoint.

Tenants and destinations are not managed by Terraform. Your application creates them through the Outpost API or SDKs.

## Requirements

To create projects, use an organization API key (`hd_org_` prefix) with the `projects.read` and `projects.write` scopes. An organization admin creates one in the dashboard; see [API Keys](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs#api-keys). If the key is limited to specific projects, it gets access to the projects it creates.

To manage only the configuration of a project that already exists, the project's own API key is enough; see [Configure a project with its own API key](#configure-a-project-with-its-own-api-key).

```terraform
terraform {
  required_providers {
    hookdeck = {
      source  = "hookdeck/hookdeck"
      version = "~> 3.2"
    }
  }
}

variable "hookdeck_org_api_key" {
  type      = string
  sensitive = true
}

provider "hookdeck" {
  api_key = var.hookdeck_org_api_key
}
```

## Create a project

```terraform
resource "hookdeck_outpost_project" "deliveries" {
  name = "customer-deliveries"
}

resource "hookdeck_outpost_config" "deliveries" {
  project_id = hookdeck_outpost_project.deliveries.id

  config = {
    TOPICS                   = "order.created,order.updated"
    RETRY_INTERVAL_SECONDS   = "60"
    MAX_RETRY_LIMIT          = "8"
    PORTAL_ORGANIZATION_NAME = "Acme"
    PORTAL_BRAND_COLOR       = "#3b82f6"
  }
}
```

Keys are Outpost environment variable names, and values are always strings. Applying creates the project, waits until it is ready, then sets the configuration.

Only the keys you set are managed. Every other key keeps its value, and a key you remove from the configuration returns to its default. The project restarts to apply a configuration change.

## Configure a project with its own API key

A pipeline that only changes a project's configuration does not need an organization API key. Use an API key of the project, with the `projects.read` and `projects.write` scopes, and leave out `project_id`: the resource configures the key's project. A project API key cannot create or delete projects.

```terraform
variable "outpost_project_api_key" {
  type      = string
  sensitive = true
}

provider "hookdeck" {
  api_key = var.outpost_project_api_key
}

resource "hookdeck_outpost_config" "deliveries" {
  config = {
    TOPICS                   = "order.created,order.updated"
    PORTAL_ORGANIZATION_NAME = "Acme"
  }
}
```

Deleting `hookdeck_outpost_config`, or removing it from the configuration, returns its keys to their defaults. To stop managing them and keep their values, remove the resource from state (`terraform state rm`, or a `removed` block).

## Use the project

Your application talks to the project through the Outpost API at `https://api.outpost.hookdeck.com/2025-07-01`, or through an Outpost SDK, with an API key of the project. Terraform does not create that key. Create it in the dashboard, in the project's Settings under Secrets. The [quickstarts](https://hookdeck.com/docs/outpost/quickstarts/hookdeck-outpost-curl) show how to create a tenant and a destination and publish an event.

## Credentials

`sensitive_config` is the same as `config`, marked sensitive. Any key can go in either map, but not in both, so put the values you want hidden in `sensitive_config`. Terraform hides them in plan output and stores them in the state, so protect the state as you would for any secret. Pass the values in as sensitive variables rather than writing them in the configuration.

```terraform
variable "otlp_headers" {
  type      = string
  sensitive = true
}

resource "hookdeck_outpost_config" "deliveries" {
  project_id = hookdeck_outpost_project.deliveries.id

  config = {
    OTEL_SERVICE_NAME           = "acme-outpost"
    OTEL_EXPORTER_OTLP_ENDPOINT = "https://otel.example.com"
  }

  sensitive_config = {
    OTEL_EXPORTER_OTLP_HEADERS = var.otlp_headers
  }
}
```

## Operator events

Operator events tell you about the project itself, for example a destination that was disabled after repeated failures (`alert.destination.disabled`) or an event that ran out of retries (`alert.attempt.exhausted_retries`). A `hookdeck_outpost_operator_event_destination` sends them to your endpoint as webhooks. It works with an organization API key or the project's own API key.

```terraform
resource "hookdeck_outpost_operator_event_destination" "alerts" {
  project_id = hookdeck_outpost_project.deliveries.id
  type       = "webhook"
  topics     = ["alert.destination.disabled", "alert.attempt.exhausted_retries"]

  config = {
    url = "https://ops.example.com/outpost-alerts"
  }
}

output "operator_events_signing_secret" {
  value     = hookdeck_outpost_operator_event_destination.alerts.credentials["secret"]
  sensitive = true
}
```

Hookdeck generates the signing secret unless `credentials` sets one. The project restarts when the topics of its enabled operator event destinations change. The [resource page](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs/resources/outpost_operator_event_destination) covers credentials.

## Read the whole configuration

`config` and `sensitive_config` on `hookdeck_outpost_config` hold only the keys you manage. The data source returns the whole configuration of a project, including values you did not set.

```terraform
data "hookdeck_outpost_project" "deliveries" {
  name = "customer-deliveries"
}

output "retry_limit" {
  value = nonsensitive(data.hookdeck_outpost_project.deliveries.config["MAX_RETRY_LIMIT"])
}
```

The data source returns everything in one attribute, `config`. It is sensitive, because it can include credentials, and it is stored in the Terraform state like every other attribute. Wrap a value in `nonsensitive()` to output it, as above, only when it is not a secret.

## Move the configuration off hookdeck_outpost_project

`config` and `sensitive_config` on `hookdeck_outpost_project` are deprecated. To move them to `hookdeck_outpost_config` without changing any value, do both in one apply:

1. Remove `config` and `sensitive_config` from `hookdeck_outpost_project`.
2. Add a `hookdeck_outpost_config` resource with the same keys and `project_id = hookdeck_outpost_project.<name>.id`.

The plan updates the project and creates the configuration resource. Applying it changes no value and does not restart the project.

## Import and deleting

The [`hookdeck_outpost_project`](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs/resources/outpost_project), [`hookdeck_outpost_config`](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs/resources/outpost_config) and [`hookdeck_outpost_operator_event_destination`](https://registry.terraform.io/providers/hookdeck/hookdeck/latest/docs/resources/outpost_operator_event_destination) resource pages cover importing and what deleting removes.
