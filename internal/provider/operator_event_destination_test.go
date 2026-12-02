package provider_test

import (
	"fmt"
	"net/http"
	"testing"

	"terraform-provider-hookdeck/internal/acc"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// One real Outpost project, with its own key: create, no change on the next
// plan, a change made outside Terraform shows and is undone, a destination
// disabled outside Terraform stays disabled, an update that changes topics,
// config and credentials, import with the organization key, and destroy,
// after which the project receives no operator events.
func TestAccOutpostOperatorEventDestination_Lifecycle(t *testing.T) {
	acc.SkipUnlessAcc(t)
	projectID := newOutpostProject(t, "tf-acc-opev-"+acc.RandSuffix())
	projectKey := newProjectKey(t, projectID)

	var destinationID string
	get := func() (map[string]any, error) {
		status, body := acc.OutpostRequest(t, projectID, http.MethodGet, "/operator-events/destinations/"+destinationID, nil)
		if status != http.StatusOK {
			return nil, fmt.Errorf("GET destination: status %d: %v", status, body)
		}
		return body, nil
	}
	checkAPI := func(check func(d map[string]any) error) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			destinationID = s.RootModule().Resources[operatorEventAddr].Primary.ID
			d, err := get()
			if err != nil {
				return err
			}
			return check(d)
		}
	}
	operatorEventsTopics := func() (any, error) {
		status, body := acc.OutpostRequest(t, projectID, http.MethodGet, "/config", nil)
		if status != http.StatusOK {
			return nil, fmt.Errorf("GET /config: status %d", status)
		}
		return body["OPERATOR_EVENTS_TOPICS"], nil
	}

	created := `  topics = ["alert.destination.disabled", "alert.attempt.exhausted_retries"]
  config = {
    url = "https://mock.hookdeck.com/tf-acc-operator-events"
  }
`
	updated := `  topics = ["*"]
  config = {
    url            = "https://mock.hookdeck.com/tf-acc-operator-events"
    custom_headers = jsonencode({ "x-env" = "acc" })
  }
  credentials = {
    secret         = "tf-acc-secret-0123456789abcdef"
    custom_headers = jsonencode({ authorization = "Bearer tf-acc" })
  }
`

	acc.TestAs(t, acc.Creds{APIKey: projectKey}, resource.TestCase{
		CheckDestroy: func(_ *terraform.State) error {
			status, _ := acc.OutpostRequest(t, projectID, http.MethodGet, "/operator-events/destinations/"+destinationID, nil)
			if status != http.StatusNotFound {
				return fmt.Errorf("destination %s: status %d after destroy, want 404", destinationID, status)
			}
			if topics, err := operatorEventsTopics(); err != nil || topics != nil {
				return fmt.Errorf("OPERATOR_EVENTS_TOPICS = %v after destroy, want unset (%v)", topics, err)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: operatorEventResource(created),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(operatorEventAddr, "project_id", projectID),
					resource.TestCheckNoResourceAttr(operatorEventAddr, "disabled_at"),
					resource.TestCheckResourceAttrSet(operatorEventAddr, "credentials.secret"),
					checkAPI(func(map[string]any) error { return nil }),
					func(_ *terraform.State) error {
						topics, err := operatorEventsTopics()
						if err == nil && topics != "alert.attempt.exhausted_retries,alert.destination.disabled" {
							err = fmt.Errorf("OPERATOR_EVENTS_TOPICS = %v", topics)
						}
						return err
					},
				),
			},
			{Config: operatorEventResource(created), PlanOnly: true},
			{
				PreConfig: func() {
					if status, body := acc.OutpostRequest(t, projectID, http.MethodPatch, "/operator-events/destinations/"+destinationID, map[string]any{"topics": []string{"*"}}); status != http.StatusOK {
						t.Fatalf("patch topics: status %d: %v", status, body)
					}
				},
				Config:             operatorEventResource(created),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: operatorEventResource(created),
				Check: checkAPI(func(d map[string]any) error {
					if fmt.Sprint(d["topics"]) != "[alert.attempt.exhausted_retries alert.destination.disabled]" {
						return fmt.Errorf("topics = %v", d["topics"])
					}
					return nil
				}),
			},
			{
				// disabled_at is read only: a destination disabled outside
				// Terraform plans no change and stays disabled.
				PreConfig: func() {
					if status, body := acc.OutpostRequest(t, projectID, http.MethodPut, "/operator-events/destinations/"+destinationID+"/disable", nil); status != http.StatusOK {
						t.Fatalf("disable: status %d: %v", status, body)
					}
				},
				Config:           operatorEventResource(created),
				ConfigPlanChecks: emptyPlan(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(operatorEventAddr, "disabled_at"),
					checkAPI(func(d map[string]any) error {
						if d["disabled_at"] == nil {
							return fmt.Errorf("disabled_at = null, want set")
						}
						return nil
					}),
				),
			},
			{
				Config: operatorEventResource(updated),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(operatorEventAddr, "disabled_at"),
					checkAPI(func(d map[string]any) error {
						credentials, _ := d["credentials"].(map[string]any)
						config, _ := d["config"].(map[string]any)
						switch {
						case fmt.Sprint(d["topics"]) != "[*]":
							return fmt.Errorf("topics = %v", d["topics"])
						case config["custom_headers"] != `{"x-env":"acc"}`:
							return fmt.Errorf("config = %v", config)
						case credentials["secret"] != "tf-acc-secret-0123456789abcdef" || credentials["custom_headers"] == nil:
							return fmt.Errorf("credentials keys = %v", keysOf(credentials))
						}
						return nil
					}),
				),
			},
			// The API masks secret header values on read: no change planned.
			{Config: operatorEventResource(updated), PlanOnly: true},
			{
				ConfigVariables: acc.OrgNoProject(t).Variables(),
				Config:          operatorEventResource(updated),
				ResourceName:    operatorEventAddr,
				ImportState:     true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return projectID + "/" + s.RootModule().Resources[operatorEventAddr].Primary.ID, nil
				},
				ImportStateVerify: true,
				// The API masks secret header values; state keeps the value applied.
				ImportStateVerifyIgnore: []string{"credentials.custom_headers"},
			},
		},
	})
}

// With the organization key, project_id picks the project: create, no
// change on the next plan, update, destroy.
func TestAccOutpostOperatorEventDestination_OrganizationKey(t *testing.T) {
	acc.SkipUnlessAcc(t)
	projectID := newOutpostProject(t, "tf-acc-opev-org-"+acc.RandSuffix())

	var destinationID string
	body := func(topics string) string {
		return fmt.Sprintf(`  project_id = %q
  topics     = [%s]
  config = {
    url = "https://mock.hookdeck.com/tf-acc-operator-events"
  }
`, projectID, topics)
	}
	checkTopics := func(want string) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			destinationID = s.RootModule().Resources[operatorEventAddr].Primary.ID
			status, d := acc.OutpostRequest(t, projectID, http.MethodGet, "/operator-events/destinations/"+destinationID, nil)
			if status != http.StatusOK {
				return fmt.Errorf("GET destination: status %d: %v", status, d)
			}
			if got := fmt.Sprint(d["topics"]); got != want {
				return fmt.Errorf("topics = %s, want %s", got, want)
			}
			return nil
		}
	}

	acc.TestAs(t, acc.OrgNoProject(t), resource.TestCase{
		CheckDestroy: func(_ *terraform.State) error {
			status, _ := acc.OutpostRequest(t, projectID, http.MethodGet, "/operator-events/destinations/"+destinationID, nil)
			if status != http.StatusNotFound {
				return fmt.Errorf("destination %s: status %d after destroy, want 404", destinationID, status)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: operatorEventResource(body(`"alert.destination.disabled"`)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(operatorEventAddr, "project_id", projectID),
					resource.TestCheckResourceAttrSet(operatorEventAddr, "credentials.secret"),
					checkTopics("[alert.destination.disabled]"),
				),
			},
			{Config: operatorEventResource(body(`"alert.destination.disabled"`)), ConfigPlanChecks: emptyPlan()},
			{
				Config: operatorEventResource(body(`"*"`)),
				Check:  checkTopics("[*]"),
			},
		},
	})
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
