package provider_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"terraform-provider-hookdeck/internal/acc"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// newOutpostProject creates an Outpost project with the organization key and
// waits until it is provisioned. It is deleted when the test ends.
func newOutpostProject(t *testing.T, name string) string {
	t.Helper()
	orgKey := acc.OrgKey(t)
	status, body := acc.Request(t, orgKey, "", http.MethodPost, "/projects", map[string]any{"name": name, "type": "outpost"})
	if status != http.StatusOK {
		t.Fatalf("POST /projects: status %d: %v", status, body)
	}
	id, _ := body["id"].(string)
	t.Cleanup(func() {
		if status, _, err := acc.Send(orgKey, "", http.MethodDelete, "/projects/"+id, nil, nil); err != nil || (status != http.StatusOK && status != http.StatusNotFound && status != http.StatusGone) {
			t.Errorf("deleting project %s: status %d, %v", id, status, err)
		}
	})
	deadline := time.Now().Add(20 * time.Minute)
	for {
		status, body := acc.OutpostRequest(t, id, http.MethodGet, "/config", nil)
		if status == http.StatusOK {
			return id
		}
		if status != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("Outpost project %s not ready: status %d: %v", id, status, body)
		}
		time.Sleep(10 * time.Second)
	}
}

// newProjectKey mints a project API key for projectID. It is deleted when
// the test ends.
func newProjectKey(t *testing.T, projectID string) string {
	t.Helper()
	orgKey := acc.OrgKey(t)
	status, body := acc.Request(t, orgKey, "", http.MethodPost, "/organizations/current/api-keys", map[string]any{
		"label":   acc.NamePrefix + acc.RandSuffix(),
		"type":    "project",
		"team_id": projectID,
	})
	key, _ := body["key"].(string)
	id, _ := body["id"].(string)
	if status != http.StatusOK || key == "" {
		t.Fatalf("minting a project key: status %d", status)
	}
	t.Cleanup(func() {
		if _, _, err := acc.Send(orgKey, "", http.MethodDelete, "/organizations/current/api-keys/"+id, nil, nil); err != nil {
			t.Errorf("deleting project key %s: %v", id, err)
		}
	})
	return key
}

// One real Outpost project for the whole test. With the project's own key:
// create, drift, update, import, and destroy resetting the managed keys. Then with
// the organization key: create and destroy again, and the configuration managed on hookdeck_outpost_project
// moves to hookdeck_outpost_config in one apply, and the final destroy
// deletes the project.
func TestAccOutpostConfig_Lifecycle(t *testing.T) {
	acc.SkipUnlessAcc(t)
	name := "tf-acc-outpost-config-" + acc.RandSuffix()
	projectID := newOutpostProject(t, name)
	projectKey := newProjectKey(t, projectID)
	project := acc.Creds{APIKey: projectKey}.Variables()
	org := acc.OrgNoProject(t).Variables()

	configValue := func(key string) (string, error) {
		status, body := acc.OutpostRequest(t, projectID, http.MethodGet, "/config", nil)
		if status != http.StatusOK {
			return "", fmt.Errorf("GET /config: status %d", status)
		}
		v, _ := body[key].(string)
		return v, nil
	}
	checkConfig := func(key, want string) resource.TestCheckFunc {
		return func(_ *terraform.State) error {
			got, err := configValue(key)
			if err == nil && got != want {
				err = fmt.Errorf("%s = %q, want %q", key, got, want)
			}
			return err
		}
	}
	patch := func(values map[string]any) func() {
		return func() {
			if status, body := acc.OutpostRequest(t, projectID, http.MethodPatch, "/config", values); status != http.StatusOK {
				t.Fatalf("PATCH /config: status %d: %v", status, body)
			}
		}
	}
	var defaultRetryLimit, defaultRetryInterval string
	captureDefault := func() {
		v, err := configValue("MAX_RETRY_LIMIT")
		if err != nil {
			t.Fatal(err)
		}
		defaultRetryLimit = v
		if defaultRetryInterval, err = configValue("RETRY_INTERVAL_SECONDS"); err != nil {
			t.Fatal(err)
		}
	}

	withKey := `  config = {
    RETRY_INTERVAL_SECONDS      = "45"
    MAX_RETRY_LIMIT             = "8"
    OTEL_EXPORTER_OTLP_ENDPOINT = "https://otel.invalid"
    OTEL_SERVICE_NAME           = "tf-acc"
  }
  sensitive_config = {
    OTEL_EXPORTER_OTLP_HEADERS = "x-acc=1"
  }
`
	updated := `  config = {
    RETRY_INTERVAL_SECONDS      = "60"
    OTEL_EXPORTER_OTLP_ENDPOINT = "https://otel.invalid"
    OTEL_SERVICE_NAME           = "tf-acc"
  }
  sensitive_config = {
    OTEL_EXPORTER_OTLP_HEADERS = "x-acc=1"
  }
`
	onProject := fmt.Sprintf(`import {
  to = hookdeck_outpost_project.test
  id = %q
}

resource "hookdeck_outpost_project" "test" {
  name = %q
%s}
`, projectID, name, `  config = {
    RETRY_INTERVAL_SECONDS      = "75"
    OTEL_EXPORTER_OTLP_ENDPOINT = "https://otel.invalid"
    OTEL_SERVICE_NAME           = "tf-acc"
  }
  sensitive_config = {
    OTEL_EXPORTER_OTLP_HEADERS = "x-acc=2"
  }
`)
	moved := fmt.Sprintf(`resource "hookdeck_outpost_project" "test" {
  name = %q
}

resource "hookdeck_outpost_config" "test" {
  project_id = hookdeck_outpost_project.test.id
  config = {
    RETRY_INTERVAL_SECONDS      = "75"
    OTEL_EXPORTER_OTLP_ENDPOINT = "https://otel.invalid"
    OTEL_SERVICE_NAME           = "tf-acc"
  }
  sensitive_config = {
    OTEL_EXPORTER_OTLP_HEADERS = "x-acc=2"
  }
}
`, name)

	acc.TestAs(t, acc.Creds{APIKey: projectKey}, resource.TestCase{
		CheckDestroy: func(_ *terraform.State) error {
			status, _ := acc.Request(t, acc.OrgKey(t), "", http.MethodGet, "/projects/"+projectID, nil)
			if status != http.StatusNotFound && status != http.StatusGone {
				return fmt.Errorf("project %s still exists (status %d)", projectID, status)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				PreConfig:       captureDefault,
				ConfigVariables: project,
				Config:          outpostConfigResource(withKey),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(outpostConfigAddr, "id", projectID),
					resource.TestCheckResourceAttr(outpostConfigAddr, "project_id", projectID),
					resource.TestCheckResourceAttr(outpostConfigAddr, "config.%", "4"),
					checkConfig("RETRY_INTERVAL_SECONDS", "45"),
					checkConfig("MAX_RETRY_LIMIT", "8"),
					checkConfig("OTEL_EXPORTER_OTLP_HEADERS", "x-acc=1"),
				),
			},
			{ConfigVariables: project, Config: outpostConfigResource(withKey), PlanOnly: true},
			{
				PreConfig:       patch(map[string]any{"PORTAL_ORGANIZATION_NAME": "tf-acc-elsewhere"}),
				ConfigVariables: project,
				Config:          outpostConfigResource(withKey),
				PlanOnly:        true,
			},
			{
				PreConfig:          patch(map[string]any{"RETRY_INTERVAL_SECONDS": "120"}),
				ConfigVariables:    project,
				Config:             outpostConfigResource(withKey),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				ConfigVariables: project,
				Config:          outpostConfigResource(updated),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(outpostConfigAddr, "config.MAX_RETRY_LIMIT"),
					checkConfig("RETRY_INTERVAL_SECONDS", "60"),
					func(s *terraform.State) error { return checkConfig("MAX_RETRY_LIMIT", defaultRetryLimit)(s) },
					checkConfig("PORTAL_ORGANIZATION_NAME", "tf-acc-elsewhere"),
				),
			},
			{
				ConfigVariables:         project,
				Config:                  outpostConfigResource(updated),
				ResourceName:            outpostConfigAddr,
				ImportState:             true,
				ImportStateId:           projectID,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"config", "sensitive_config"},
			},
			{
				ConfigVariables: project,
				Config:          noResources,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error { return checkConfig("RETRY_INTERVAL_SECONDS", defaultRetryInterval)(s) },
					checkConfig("OTEL_EXPORTER_OTLP_HEADERS", ""),
					checkConfig("PORTAL_ORGANIZATION_NAME", "tf-acc-elsewhere"),
				),
			},
			{
				ConfigVariables: org,
				Config:          outpostConfigResource(fmt.Sprintf("  project_id = %q\n", projectID) + updated),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkConfig("RETRY_INTERVAL_SECONDS", "60"),
					checkConfig("OTEL_EXPORTER_OTLP_HEADERS", "x-acc=1"),
				),
			},
			{
				ConfigVariables: org,
				Config:          noResources,
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error { return checkConfig("RETRY_INTERVAL_SECONDS", defaultRetryInterval)(s) },
					checkConfig("OTEL_EXPORTER_OTLP_HEADERS", ""),
					checkConfig("PORTAL_ORGANIZATION_NAME", "tf-acc-elsewhere"),
				),
			},
			{
				ConfigVariables: org,
				Config:          onProject,
				Check: resource.ComposeAggregateTestCheckFunc(
					checkConfig("RETRY_INTERVAL_SECONDS", "75"),
					checkConfig("OTEL_EXPORTER_OTLP_HEADERS", "x-acc=2"),
					checkConfig("PORTAL_ORGANIZATION_NAME", "tf-acc-elsewhere"),
				),
			},
			{
				ConfigVariables: org,
				Config:          moved,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(outpostAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(outpostConfigAddr, plancheck.ResourceActionCreate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(outpostAddr, "config.%"),
					resource.TestCheckResourceAttr(outpostConfigAddr, "project_id", projectID),
					checkConfig("RETRY_INTERVAL_SECONDS", "75"),
					checkConfig("OTEL_EXPORTER_OTLP_HEADERS", "x-acc=2"),
				),
			},
			{ConfigVariables: org, Config: moved, PlanOnly: true},
		},
	})
}
