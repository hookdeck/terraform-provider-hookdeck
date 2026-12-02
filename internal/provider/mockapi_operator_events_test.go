package provider_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"terraform-provider-hookdeck/internal/acc"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const operatorEventAddr = "hookdeck_outpost_operator_event_destination.test"

// mockOperatorEventDestination is an operator event destination in the mock
// Outpost API.
type mockOperatorEventDestination struct {
	project     string
	id          string
	typ         string
	topics      []string
	filter      map[string]any
	config      map[string]string
	credentials map[string]string
	createdAt   string
	updatedAt   string
	disabledAt  *string
}

// view is the destination as the API returns it. Like the API, it masks the
// values of secret headers.
func (d *mockOperatorEventDestination) view() map[string]any {
	credentials := map[string]string{}
	for k, v := range d.credentials {
		if k == "custom_headers" {
			var headers map[string]string
			_ = json.Unmarshal([]byte(v), &headers)
			for h := range headers {
				headers[h] = "********"
			}
			masked, _ := json.Marshal(headers)
			v = string(masked)
		}
		credentials[k] = v
	}
	out := map[string]any{
		"id": d.id, "tenant_id": d.project, "type": d.typ, "topics": d.topics,
		"config": d.config, "credentials": credentials, "target": d.config["url"],
		"created_at": d.createdAt, "updated_at": d.updatedAt, "disabled_at": d.disabledAt,
	}
	if len(d.filter) > 0 {
		out["filter"] = d.filter
	}
	return out
}

var operatorEventPath = regexp.MustCompile(`^/operator-events/destinations(?:/([^/]+))?(?:/(enable|disable))?$`)

// handleOperatorEvents serves the operator event destination routes the way
// the API does: create drops filter, config and credentials are merge
// patches, an empty filter removes it, the type cannot change, and a write
// can answer 409 OUTPOST_CONFIG_LOCKED after making its change.
func (m *mockAPI) handleOperatorEvents(w http.ResponseWriter, r *http.Request, projectID, path string) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	m.requests[len(m.requests)-1].body = copyJSON(body)

	match := operatorEventPath.FindStringSubmatch(path)
	if match == nil {
		apiError(w, 404, "NOT_FOUND", "Not Found", nil)
		return
	}
	id, action := match[1], match[2]
	if id == "" {
		switch r.Method {
		case http.MethodGet:
			out := []map[string]any{}
			for _, d := range m.operatorEvents {
				if d.project == projectID {
					out = append(out, d.view())
				}
			}
			writeJSON(w, 200, out)
		case http.MethodPost:
			m.createOperatorEventDestination(w, projectID, body)
		default:
			apiError(w, 404, "NOT_FOUND", "Not Found", nil)
		}
		return
	}

	d, ok := m.operatorEvents[id]
	if !ok || d.project != projectID {
		apiError(w, 404, "NOT_FOUND", "destination not found", nil)
		return
	}
	switch {
	case r.Method == http.MethodGet && action == "":
		writeJSON(w, 200, d.view())
		return
	case r.Method == http.MethodPatch && action == "":
		if !m.patchOperatorEventDestination(w, d, body) {
			return
		}
	case r.Method == http.MethodPut && action == "disable":
		if d.disabledAt == nil {
			t := m.nextTime()
			d.disabledAt = &t
		}
	case r.Method == http.MethodPut && action == "enable":
		d.disabledAt = nil
	case r.Method == http.MethodDelete && action == "":
		delete(m.operatorEvents, id)
	default:
		apiError(w, 404, "NOT_FOUND", "Not Found", nil)
		return
	}
	d.updatedAt = m.nextTime()
	if m.operatorEventLocks > 0 {
		m.operatorEventLocks--
		apiError(w, 409, "OUTPOST_CONFIG_LOCKED", "The configuration is being updated", nil)
		return
	}
	writeJSON(w, 200, d.view())
}

func (m *mockAPI) createOperatorEventDestination(w http.ResponseWriter, projectID string, body map[string]any) {
	m.seq++
	d := &mockOperatorEventDestination{
		project:     projectID,
		id:          fmt.Sprintf("des_opev%d", m.seq),
		typ:         fmt.Sprint(body["type"]),
		config:      map[string]string{},
		credentials: map[string]string{},
		createdAt:   m.nextTime(),
	}
	d.updatedAt = d.createdAt
	d.topics = topicsOf(body["topics"])
	for k, v := range asMap(body["config"]) {
		d.config[k] = fmt.Sprint(v)
	}
	for k, v := range asMap(body["credentials"]) {
		d.credentials[k] = fmt.Sprint(v)
	}
	if _, ok := d.credentials["secret"]; !ok {
		d.credentials["secret"] = fmt.Sprintf("generated-secret-%d", m.seq)
	}
	m.operatorEvents[d.id] = d
	writeJSON(w, 200, d.view())
}

func (m *mockAPI) patchOperatorEventDestination(w http.ResponseWriter, d *mockOperatorEventDestination, body map[string]any) bool {
	if t, ok := body["type"]; ok && t != d.typ {
		apiError(w, 422, "UNPROCESSABLE_ENTITY", "type cannot be updated", nil)
		return false
	}
	if f, ok := body["filter"]; ok && f == nil {
		apiError(w, 422, "UNPROCESSABLE_ENTITY", "filter must be of type object", nil)
		return false
	}
	if topics, ok := body["topics"]; ok {
		d.topics = topicsOf(topics)
	}
	if f, ok := body["filter"]; ok {
		d.filter = asMap(f)
	}
	mergeStrings(d.config, asMap(body["config"]))
	mergeStrings(d.credentials, asMap(body["credentials"]))
	return true
}

func mergeStrings(stored map[string]string, patch map[string]any) {
	for k, v := range patch {
		if v == nil {
			delete(stored, k)
		} else {
			stored[k] = fmt.Sprint(v)
		}
	}
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func topicsOf(v any) []string {
	if v == "*" {
		return []string{"*"}
	}
	out := []string{}
	list, _ := v.([]any)
	for _, t := range list {
		out = append(out, fmt.Sprint(t))
	}
	return out
}

// operatorEventRequests returns the recorded requests to the operator event
// destination routes, as "METHOD path body".
func (m *mockAPI) operatorEventRequests() []string {
	var out []string
	for _, r := range m.requestsTo("/operator-events/destinations") {
		if r.method == http.MethodGet {
			continue
		}
		line := r.method + " " + r.path
		if r.body != nil {
			b, _ := json.Marshal(r.body)
			line += " " + string(b)
		}
		out = append(out, line)
	}
	return out
}

func checkOperatorEventWrites(m *mockAPI, before *int, want ...string) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		got := m.operatorEventRequests()[*before:]
		if len(got) == 0 {
			got = nil
		}
		if len(want) == 0 {
			want = nil
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Errorf("writes = %q, want %q", got, want)
		}
		return nil
	}
}

func checkOperatorEventStored(m *mockAPI, check func(d *mockOperatorEventDestination) error) resource.TestCheckFunc {
	return func(_ *terraform.State) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if len(m.operatorEvents) != 1 {
			return fmt.Errorf("%d destinations stored, want 1", len(m.operatorEvents))
		}
		for _, d := range m.operatorEvents {
			return check(d)
		}
		return nil
	}
}

func operatorEventResource(body string) string {
	return "resource \"hookdeck_outpost_operator_event_destination\" \"test\" {\n  type = \"webhook\"\n" + body + "}\n"
}

const operatorEventBasic = `  topics = ["alert.destination.disabled"]
  config = {
    url = "https://example.test/alerts"
  }
`

// With the project's own key: create returns the generated secret, an apply
// with nothing to change sends nothing, a change made outside Terraform shows
// in the plan and is undone, a filter set outside Terraform is left alone, a
// config key removed from the configuration is removed from the destination,
// and destroy deletes.
func TestAccMock_OperatorEventDestination_Lifecycle(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOutpostKeyOut)
	var writes int
	remember := func() { writes = len(m.operatorEventRequests()) }

	withHeaders := `  topics = ["*"]
  config = {
    url            = "https://example.test/alerts"
    custom_headers = jsonencode({ "x-env" = "prod" })
  }
`

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{
				PreConfig: remember,
				Config:    operatorEventResource(operatorEventBasic),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(operatorEventAddr, "project_id", "tm_out"),
					resource.TestCheckResourceAttr(operatorEventAddr, "credentials.secret", "generated-secret-1"),
					resource.TestCheckNoResourceAttr(operatorEventAddr, "disabled_at"),
					resource.TestCheckResourceAttr(operatorEventAddr, "target", "https://example.test/alerts"),
					checkOperatorEventWrites(m, &writes,
						`POST /operator-events/destinations {"config":{"url":"https://example.test/alerts"},"topics":["alert.destination.disabled"],"type":"webhook"}`,
					),
				),
			},
			{
				PreConfig:        remember,
				Config:           operatorEventResource(operatorEventBasic),
				ConfigPlanChecks: emptyPlan(),
				Check:            checkOperatorEventWrites(m, &writes),
			},
			{
				// Changed outside Terraform: the topics show in the plan;
				// disabled_at and the filter are not managed.
				PreConfig: func() {
					m.update(func() {
						d := m.operatorEvents["des_opev1"]
						d.topics = []string{"*"}
						disabled := mockTime
						d.disabledAt = &disabled
						d.filter = map[string]any{"data": map[string]any{"tenant_id": "t1"}}
					})
				},
				Config:             operatorEventResource(operatorEventBasic),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				// The apply restores the topics and leaves the filter and the
				// disabled destination as they are.
				PreConfig: remember,
				Config:    operatorEventResource(operatorEventBasic),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkOperatorEventWrites(m, &writes,
						`PATCH /operator-events/destinations/des_opev1 {"topics":["alert.destination.disabled"]}`,
					),
					resource.TestCheckResourceAttr(operatorEventAddr, "disabled_at", mockTime),
					func(_ *terraform.State) error {
						var filter map[string]any
						m.update(func() { filter = m.operatorEvents["des_opev1"].filter })
						if fmt.Sprint(filter) != "map[data:map[tenant_id:t1]]" {
							return fmt.Errorf("filter = %v, want it left as set", filter)
						}
						return nil
					},
				),
			},
			{
				PreConfig: remember,
				Config:    operatorEventResource(withHeaders),
				Check: checkOperatorEventWrites(m, &writes,
					`PATCH /operator-events/destinations/des_opev1 {"config":{"custom_headers":"{\"x-env\":\"prod\"}"},"topics":["*"]}`,
				),
			},
			{
				PreConfig: remember,
				Config:    operatorEventResource(operatorEventBasic),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkOperatorEventWrites(m, &writes,
						`PATCH /operator-events/destinations/des_opev1 {"config":{"custom_headers":null},"topics":["alert.destination.disabled"]}`,
					),
					resource.TestCheckNoResourceAttr(operatorEventAddr, "config.custom_headers"),
				),
			},
			{
				// The type cannot change in place: replaced.
				Config: strings.Replace(operatorEventResource(operatorEventBasic), `"webhook"`, `"other"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(operatorEventAddr, plancheck.ResourceActionReplace),
				}},
				Check: resource.TestCheckResourceAttr(operatorEventAddr, "type", "other"),
			},
		},
		CheckDestroy: func(_ *terraform.State) error {
			if n := len(m.operatorEvents); n != 0 {
				return fmt.Errorf("%d destinations left after destroy", n)
			}
			return nil
		},
	})
}

// Credentials: values the API masks on read do not show as a change, the
// generated secret is kept alongside the keys the user sets, and a key
// removed from the configuration is removed from the destination. Leaving
// credentials out keeps them.
func TestAccMock_OperatorEventDestination_Credentials(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOutpostKeyOut)
	var writes int
	remember := func() { writes = len(m.operatorEventRequests()) }

	withHeaders := operatorEventBasic + `  credentials = {
    custom_headers = jsonencode({ authorization = "Bearer x" })
  }
`
	withSecret := operatorEventBasic + `  credentials = {
    secret = "my-secret"
  }
`

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: operatorEventResource(withHeaders),
				Check: checkOperatorEventStored(m, func(d *mockOperatorEventDestination) error {
					if d.credentials["custom_headers"] != `{"authorization":"Bearer x"}` || d.credentials["secret"] == "" {
						return fmt.Errorf("credentials = %v", d.credentials)
					}
					return nil
				}),
			},
			{
				// The masked header value and the generated secret plan nothing.
				PreConfig:        remember,
				Config:           operatorEventResource(withHeaders),
				ConfigPlanChecks: emptyPlan(),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkOperatorEventWrites(m, &writes),
					resource.TestCheckResourceAttr(operatorEventAddr, "credentials.secret", "generated-secret-1"),
					resource.TestCheckResourceAttr(operatorEventAddr, "credentials.custom_headers", `{"authorization":"Bearer x"}`),
				),
			},
			{
				PreConfig: remember,
				Config:    operatorEventResource(withSecret),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkOperatorEventWrites(m, &writes,
						`PATCH /operator-events/destinations/des_opev1 {"credentials":{"custom_headers":null,"secret":"my-secret"}}`,
					),
					checkOperatorEventStored(m, func(d *mockOperatorEventDestination) error {
						if !reflect.DeepEqual(d.credentials, map[string]string{"secret": "my-secret"}) {
							return fmt.Errorf("credentials = %v", d.credentials)
						}
						return nil
					}),
				),
			},
			{
				// No longer managed: kept as they are.
				PreConfig: remember,
				Config:    operatorEventResource(operatorEventBasic),
				Check: resource.ComposeAggregateTestCheckFunc(
					checkOperatorEventWrites(m, &writes),
					resource.TestCheckResourceAttr(operatorEventAddr, "credentials.secret", "my-secret"),
				),
			},
		},
	})
}

// With an organization key the project comes from project_id; import takes
// <project_id>/<id>. A destination deleted outside Terraform leaves state and
// is created again.
func TestAccMock_OperatorEventDestination_ImportAndDeletedOutside(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOrgKey)
	config := operatorEventResource("  project_id = \"tm_out2\"\n" + operatorEventBasic)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check:  resource.TestCheckResourceAttr(operatorEventAddr, "project_id", "tm_out2"),
			},
			{
				Config:            config,
				ResourceName:      operatorEventAddr,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) {
					return "tm_out2/" + s.RootModule().Resources[operatorEventAddr].Primary.ID, nil
				},
			},
			{
				Config:      config,
				ImportState: true, ResourceName: operatorEventAddr, ImportStateId: "des_opev1",
				ExpectError: regexp.MustCompile(`Import the resource as <project_id>/<id>`),
			},
			{
				PreConfig: func() { m.update(func() { delete(m.operatorEvents, "des_opev1") }) },
				Config:    config,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(operatorEventAddr, plancheck.ResourceActionCreate),
				}},
			},
		},
	})
}

// A write that meets the configuration lock is sent again: the API made the
// change before it answered 409, and the body holds absolute values.
func TestAccMock_OperatorEventDestination_RetriesLockedWrites(t *testing.T) {
	acc.SkipUnlessAcc(t)
	m := mockOutpostConfigOrganization(t)
	acc.UseAPIKey(t, mockOutpostKeyOut)
	var writes int
	remember := func() {
		writes = len(m.operatorEventRequests())
		m.update(func() { m.operatorEventLocks = 1 })
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acc.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: operatorEventResource(operatorEventBasic)},
			{
				PreConfig: remember,
				Config:    operatorEventResource(strings.Replace(operatorEventBasic, `"alert.destination.disabled"`, `"*"`, 1)),
				Check: checkOperatorEventWrites(m, &writes,
					`PATCH /operator-events/destinations/des_opev1 {"topics":["*"]}`,
					`PATCH /operator-events/destinations/des_opev1 {"topics":["*"]}`,
				),
			},
		},
	})
}
