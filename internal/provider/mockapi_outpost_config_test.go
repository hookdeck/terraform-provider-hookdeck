package provider_test

import (
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"testing"

	"terraform-provider-hookdeck/internal/acc"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const (
	outpostConfigAddr  = "hookdeck_outpost_config.test"
	mockOutpostKeyOut  = "hd_mock_outpost_out"
	mockOutpostKeyOut2 = "hd_mock_outpost_out2"
	noResources        = "locals {}\n"
)

// mockOutpostConfigOrganization is mockOrganization with two Outpost projects,
// tm_out and tm_out2, each with a project key.
func mockOutpostConfigOrganization(t *testing.T) *mockAPI {
	t.Helper()
	m := mockOrganization(t)
	m.addProject("tm_out", "deliveries", "outpost")
	m.addProject("tm_out2", "other", "outpost")
	m.addKey(mockOutpostKeyOut, mockKey{org: mockOrg, project: "tm_out"})
	m.addKey(mockOutpostKeyOut2, mockKey{org: mockOrg, project: "tm_out2"})
	return m
}

func outpostConfigResource(body string) string {
	return "resource \"hookdeck_outpost_config\" \"test\" {\n" + body + "}\n"
}

func checkOverrides(m *mockAPI, projectID string, want map[string]string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if got := m.outposts[projectID].overrides; !reflect.DeepEqual(got, want) {
			return fmt.Errorf("%s overrides = %v, want %v", projectID, got, want)
		}
		return nil
	}
}

func checkPatchCount(m *mockAPI, before *int, want int) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		if got := len(m.sentPatches()) - *before; got != want {
			return fmt.Errorf("%d PATCH /config requests, want %d: %s", got, want, formatPatches(m.sentPatches()[*before:]))
		}
		return nil
	}
}

// With a project key, no project is named anywhere: the key's own project is
// configured. An apply with nothing to change sends nothing, a managed key
// changed elsewhere shows in the plan, a key the user does not manage never
// does, and removing a key resets it. Destroying resets the managed keys and
// leaves the others.
func TestAccMock_OutpostConfig_ProjectKeyLifecycle(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOutpostKeyOut)
	var patches int
	remember := func() { patches = len(m.sentPatches()) }

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: outpostConfigResource(outpostBasic),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(outpostConfigAddr, "id", "tm_out"),
					resource.TestCheckResourceAttr(outpostConfigAddr, "project_id", "tm_out"),
					resource.TestCheckResourceAttr(outpostConfigAddr, "config.%", "2"),
					resource.TestCheckResourceAttr(outpostConfigAddr, "sensitive_config.OTEL_EXPORTER_OTLP_HEADERS", "k=v"),
					checkSentPatches(m, map[string]*string{
						"TOPICS": ptr("a,b"), "RETRY_INTERVAL_SECONDS": ptr("60"), "OTEL_EXPORTER_OTLP_HEADERS": ptr("k=v"),
					}),
					func(_ *terraform.State) error {
						for _, r := range m.requests {
							if r.method == http.MethodPatch && r.key != mockOutpostKeyOut {
								return fmt.Errorf("PATCH sent with key %s", r.key)
							}
						}
						return nil
					},
				),
			},
			{
				PreConfig:        remember,
				Config:           outpostConfigResource(outpostBasic),
				ConfigPlanChecks: emptyPlan(),
				Check:            checkPatchCount(m, &patches, 0),
			},
			{
				PreConfig: func() { m.update(func() { m.outposts["tm_out"].overrides["MAX_RETRY_LIMIT"] = "3" }) },
				Config:    outpostConfigResource(outpostBasic),
				PlanOnly:  true,
			},
			{
				PreConfig:          func() { m.update(func() { m.outposts["tm_out"].overrides["TOPICS"] = "x" }) },
				Config:             outpostConfigResource(outpostBasic),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				PreConfig: remember,
				Config:    outpostConfigResource("  config = {\n    RETRY_INTERVAL_SECONDS = \"90\"\n  }\n  sensitive_config = {\n    OTEL_EXPORTER_OTLP_HEADERS = \"k=v\"\n  }\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(outpostConfigAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(outpostConfigAddr, tfjsonpath.New("project_id"), knownvalue.StringExact("tm_out")),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(outpostConfigAddr, "config.%", "1"),
					resource.TestCheckNoResourceAttr(outpostConfigAddr, "config.TOPICS"),
					checkPatchCount(m, &patches, 1),
					func(_ *terraform.State) error {
						patches := m.sentPatches()
						want := map[string]*string{"RETRY_INTERVAL_SECONDS": ptr("90"), "TOPICS": nil}
						if got := patches[len(patches)-1]; !reflect.DeepEqual(got, want) {
							return fmt.Errorf("PATCH body = %s", formatPatches([]map[string]*string{got}))
						}
						return nil
					},
				),
			},
			{
				PreConfig: remember,
				Config:    noResources,
				Check: resource.ComposeAggregateTestCheckFunc(
					checkPatchCount(m, &patches, 1),
					func(_ *terraform.State) error {
						patches := m.sentPatches()
						want := map[string]*string{"RETRY_INTERVAL_SECONDS": nil, "OTEL_EXPORTER_OTLP_HEADERS": nil}
						if got := patches[len(patches)-1]; !reflect.DeepEqual(got, want) {
							return fmt.Errorf("PATCH body = %s", formatPatches([]map[string]*string{got}))
						}
						return nil
					},
					checkOverrides(m, "tm_out", map[string]string{"MAX_RETRY_LIMIT": "3"}),
				),
			},
		},
	})
}

// Values Outpost already holds are not sent again on create.
func TestAccMock_OutpostConfig_CreateMatchingSendsNothing(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	m.update(func() {
		m.outposts["tm_out"].overrides = map[string]string{"TOPICS": "a,b", "RETRY_INTERVAL_SECONDS": "60", "OTEL_EXPORTER_OTLP_HEADERS": "k=v"}
	})
	acc.UseAPIKey(t, mockOutpostKeyOut)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: outpostConfigResource(outpostBasic),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(outpostConfigAddr, "config.TOPICS", "a,b"),
				checkSentPatches(m),
			),
		}},
	})
}

// Import takes the project ID. The first plan adds the configured keys, and
// applying them sends nothing when they match. A project key cannot import
// another project's configuration.
func TestAccMock_OutpostConfig_Import(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	m.update(func() {
		m.outposts["tm_out"].overrides = map[string]string{"TOPICS": "a,b", "RETRY_INTERVAL_SECONDS": "60", "OTEL_EXPORTER_OTLP_HEADERS": "k=v"}
	})
	acc.UseAPIKey(t, mockOutpostKeyOut)
	importBlock := func(id string) string {
		return fmt.Sprintf("import {\n  to = hookdeck_outpost_config.test\n  id = %q\n}\n", id)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      importBlock("tm_out2") + outpostConfigResource(outpostBasic),
				ExpectError: regexp.MustCompile(`Project mismatch`),
			},
			{
				Config: importBlock("tm_out") + outpostConfigResource(outpostBasic),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(outpostConfigAddr, "id", "tm_out"),
					resource.TestCheckResourceAttr(outpostConfigAddr, "config.TOPICS", "a,b"),
					checkSentPatches(m),
				),
			},
		},
	})
}

// With an organization key and no provider project_id, project_id is
// required. Changing it resets the keys in the old project and sets them in
// the new one.
func TestAccMock_OutpostConfig_OrganizationKey(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOrgKey)
	in := func(project string) string {
		return outpostConfigResource(fmt.Sprintf("  project_id = %q\n  config = {\n    TOPICS = \"a\"\n  }\n", project))
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      outpostConfigResource("  config = {\n    TOPICS = \"a\"\n  }\n"),
				ExpectError: regexp.MustCompile(`Missing project_id`),
			},
			{
				Config: in("tm_out"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(outpostConfigAddr, "id", "tm_out"),
					checkOverrides(m, "tm_out", map[string]string{"TOPICS": "a"}),
				),
			},
			{
				Config: in("tm_out2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(outpostConfigAddr, plancheck.ResourceActionReplace),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(outpostConfigAddr, "id", "tm_out2"),
					checkOverrides(m, "tm_out", map[string]string{}),
					checkOverrides(m, "tm_out2", map[string]string{"TOPICS": "a"}),
				),
			},
		},
	})
}

// A project key of another project cannot reach the configuration in
// state: plan fails and the state is kept.
func TestAccMock_OutpostConfig_OtherProjectKey(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOutpostKeyOut)
	config := outpostConfigResource("  config = {\n    TOPICS = \"a\"\n  }\n")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig:   func() { acc.UseAPIKey(t, mockOutpostKeyOut2) },
				Config:      config,
				ExpectError: regexp.MustCompile(`Project not reachable`),
			},
			{
				PreConfig: func() { acc.UseAPIKey(t, mockOutpostKeyOut) },
				Config:    config,
				Check:     checkOverrides(m, "tm_out", map[string]string{"TOPICS": "a"}),
			},
		},
	})
}

// A deleted project leaves state on refresh.
func TestAccMock_OutpostConfig_ProjectDeleted(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOrgKey)
	config := outpostConfigResource("  project_id = \"tm_out\"\n  config = {\n    TOPICS = \"a\"\n  }\n")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{
				PreConfig: func() {
					m.update(func() {
						delete(m.projects, "tm_out")
						delete(m.outposts, "tm_out")
					})
				},
				Config:             config,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// Moving the configuration from hookdeck_outpost_project to
// hookdeck_outpost_config in one apply changes no value: removing config and
// sensitive_config from the project sends no null, and the new resource finds
// the values already set.
func TestAccMock_OutpostConfig_MigrateFromProject(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostOrganization(t)
	var patches int
	moved := outpostConfig("deliveries", "") + outpostConfigResource("  project_id = hookdeck_outpost_project.test.id\n"+outpostBasic)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: outpostConfig("deliveries", outpostBasic)},
			{
				PreConfig: func() { patches = len(m.sentPatches()) },
				Config:    moved,
				Check: resource.ComposeAggregateTestCheckFunc(
					checkPatchCount(m, &patches, 0),
					resource.TestCheckNoResourceAttr(outpostAddr, "config.%"),
					resource.TestCheckResourceAttr(outpostConfigAddr, "config.TOPICS", "a,b"),
					func(s *terraform.State) error {
						id := s.RootModule().Resources[outpostAddr].Primary.ID
						return checkOverrides(m, id, map[string]string{
							"TOPICS": "a,b", "RETRY_INTERVAL_SECONDS": "60", "OTEL_EXPORTER_OTLP_HEADERS": "k=v",
						})(s)
					},
				),
			},
			{Config: moved, ConfigPlanChecks: emptyPlan()},
		},
	})
}

// On hookdeck_outpost_project, removing one of the two maps leaves its keys'
// values as they are; removing a key from a map that is still set resets it.
func TestAccMock_OutpostProject_RemovingAMapReleasesItsKeys(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostOrganization(t)
	var patches int

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: outpostConfig("deliveries", outpostBasic)},
			{
				PreConfig: func() { patches = len(m.sentPatches()) },
				Config:    outpostConfig("deliveries", "  config = {\n    TOPICS = \"a,b\"\n  }\n"),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkPatchCount(m, &patches, 1),
					resource.TestCheckNoResourceAttr(outpostAddr, "sensitive_config.%"),
					func(_ *terraform.State) error {
						patches := m.sentPatches()
						want := map[string]*string{"RETRY_INTERVAL_SECONDS": nil}
						if got := patches[len(patches)-1]; !reflect.DeepEqual(got, want) {
							return fmt.Errorf("PATCH body = %s, want only RETRY_INTERVAL_SECONDS:null", formatPatches([]map[string]*string{got}))
						}
						return nil
					},
					func(s *terraform.State) error {
						id := s.RootModule().Resources[outpostAddr].Primary.ID
						return checkOverrides(m, id, map[string]string{"TOPICS": "a,b", "OTEL_EXPORTER_OTLP_HEADERS": "k=v"})(s)
					},
				),
			},
		},
	})
}

// With an organization key and a provider project_id, the resource is in the
// provider's project; pointing the provider at another project replaces it.
func TestAccMock_OutpostConfig_ProviderProject(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOrgKey)
	acc.UseProject(t, "tm_out")
	config := outpostConfigResource("  config = {\n    TOPICS = \"a\"\n  }\n")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(outpostConfigAddr, "project_id", "tm_out"),
					checkOverrides(m, "tm_out", map[string]string{"TOPICS": "a"}),
				),
			},
			{
				PreConfig: func() { acc.UseProject(t, "tm_out2") },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(outpostConfigAddr, plancheck.ResourceActionReplace),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(outpostConfigAddr, "project_id", "tm_out2"),
					checkOverrides(m, "tm_out2", map[string]string{"TOPICS": "a"}),
				),
			},
		},
	})
}

// A move to a project the key cannot reach fails at plan, and state stays
// in the old project.
func TestAccMock_OutpostConfig_ReplaceIntoUnreachableProject(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	m.addKey("hd_org_limited", mockKey{org: mockOrg, grants: map[string]bool{"tm_out": true}})
	acc.UseAPIKey(t, "hd_org_limited")
	in := func(project string) string {
		return outpostConfigResource(fmt.Sprintf("  project_id = %q\n  config = {\n    TOPICS = \"a\"\n  }\n", project))
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: in("tm_out")},
			{Config: in("tm_out2"), ExpectError: regexp.MustCompile(`Error reading Outpost configuration`)},
			{Config: in("tm_out"), PlanOnly: true},
		},
	})
}

// A project that is not provisioned yet: create fails, and a refresh keeps
// the state as it is.
func TestAccMock_OutpostConfig_NotProvisioned(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOutpostKeyOut)
	config := outpostConfigResource("  config = {\n    TOPICS = \"a\"\n  }\n")
	provisioned := func(ready bool) func() {
		return func() {
			m.update(func() {
				m.outposts["tm_out"].notProvisioned = 0
				if !ready {
					m.outposts["tm_out"].notProvisioned = -1
				}
			})
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{PreConfig: provisioned(false), Config: config, ExpectError: regexp.MustCompile(`Outpost project is not ready`)},
			{PreConfig: provisioned(true), Config: config},
			{PreConfig: provisioned(false), Config: config, PlanOnly: true},
			{PreConfig: provisioned(true), Config: config, PlanOnly: true},
		},
	})
}

// An organization key imports by project ID too.
func TestAccMock_OutpostConfig_ImportWithOrganizationKey(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	m.update(func() { m.outposts["tm_out2"].overrides = map[string]string{"TOPICS": "a"} })
	acc.UseAPIKey(t, mockOrgKey)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: "import {\n  to = hookdeck_outpost_config.test\n  id = \"tm_out2\"\n}\n" +
				outpostConfigResource("  project_id = \"tm_out2\"\n  config = {\n    TOPICS = \"a\"\n  }\n"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(outpostConfigAddr, "project_id", "tm_out2"),
				checkSentPatches(m),
			),
		}},
	})
}

// A reset the API refuses fails the destroy and keeps the resource in state.
func TestAccMock_OutpostConfig_DestroyRejected(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOutpostKeyOut)
	config := outpostConfigResource("  config = {\n    OTEL_SERVICE_NAME = \"svc\"\n  }\n")
	reject := func(on bool) func() {
		return func() {
			m.update(func() { m.outposts["tm_out"].rejectReset = map[string]bool{"OTEL_SERVICE_NAME": on} })
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			{PreConfig: reject(true), Config: noResources, ExpectError: regexp.MustCompile(`Error resetting Outpost configuration`)},
			{Config: config, PlanOnly: true},
			{
				PreConfig: reject(false),
				Config:    noResources,
				Check:     checkOverrides(m, "tm_out", map[string]string{}),
			},
		},
	})
}
