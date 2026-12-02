resource "random_password" "operator_events_secret" {
  length  = 32
  special = false
}

# With the project's own API key, the destination is created in that key's project.
# With an organization API key, set project_id.
resource "hookdeck_outpost_operator_event_destination" "alerts" {
  type = "webhook"

  # ["*"] receives every topic, including topics added later.
  topics = [
    "alert.destination.disabled",
    "alert.attempt.exhausted_retries",
  ]

  config = {
    url            = "https://ops.example.com/outpost-alerts"
    custom_headers = jsonencode({ "x-source" = "outpost" })
  }

  # Optional. Without a secret, Hookdeck generates one: leave credentials out
  # and read it from credentials["secret"].
  credentials = {
    secret = random_password.operator_events_secret.result
  }
}
