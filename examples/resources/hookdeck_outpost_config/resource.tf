variable "otlp_headers" {
  type      = string
  sensitive = true
}

# With the project's own API key, this configures that key's project.
# With an organization API key, set project_id.
resource "hookdeck_outpost_config" "example" {
  # Outpost environment variables to manage. Keys you leave out keep their value.
  config = {
    TOPICS                      = "order.created,order.updated"
    RETRY_INTERVAL_SECONDS      = "60"
    PORTAL_ORGANIZATION_NAME    = "Acme"
    OTEL_SERVICE_NAME           = "acme-outpost"
    OTEL_EXPORTER_OTLP_ENDPOINT = "https://otel.example.com"
  }

  # Same as config, but the values are hidden in plan output.
  sensitive_config = {
    OTEL_EXPORTER_OTLP_HEADERS = var.otlp_headers
  }
}
