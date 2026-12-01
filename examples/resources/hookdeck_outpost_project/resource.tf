resource "hookdeck_outpost_project" "example" {
  name = "production-outpost"

  # Deleting a project deletes everything in it.
  # lifecycle {
  #   prevent_destroy = true
  # }
}

resource "hookdeck_outpost_config" "example" {
  project_id = hookdeck_outpost_project.example.id

  config = {
    TOPICS                 = "order.created,order.updated"
    RETRY_INTERVAL_SECONDS = "60"
  }
}
