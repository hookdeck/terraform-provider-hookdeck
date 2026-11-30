package project

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"terraform-provider-hookdeck/internal/projectscope"
	"terraform-provider-hookdeck/internal/sdkclient"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func outpostConfigState(t *testing.T, r *outpostConfigResource, projectID string, config, sensitive map[string]string) tfsdk.State {
	t.Helper()
	ctx := context.Background()
	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	toMap := func(m map[string]string) types.Map {
		if m == nil {
			return types.MapNull(types.StringType)
		}
		v, _ := types.MapValueFrom(ctx, types.StringType, m)
		return v
	}
	state := tfsdk.State{Schema: schemaResp.Schema}
	model := outpostConfigModel{
		ID:                types.StringValue(projectID),
		ProjectID:         types.StringValue(projectID),
		outpostConfigMaps: outpostConfigMaps{Config: toMap(config), SensitiveConfig: toMap(sensitive)},
	}
	if diags := state.Set(ctx, &model); diags.HasError() {
		t.Fatal(diags)
	}
	return state
}

func TestOutpostConfigDelete(t *testing.T) {
	const (
		teamNotFound = `{"message":"Team Not Found"}`
		managedLive  = `{"TOPICS":"a","RETRY_INTERVAL_SECONDS":"60","OTEL_EXPORTER_OTLP_HEADERS":"k=v","MAX_RETRY_LIMIT":"3"}`
	)
	config := map[string]string{"TOPICS": "a", "RETRY_INTERVAL_SECONDS": "60"}
	sensitive := map[string]string{"OTEL_EXPORTER_OTLP_HEADERS": "k=v"}
	tests := []struct {
		name              string
		scope             projectscope.Scope
		config, sensitive map[string]string
		responses         []response
		wantCalls         []string
		wantPatch         string
		wantError         string
	}{
		{
			name: "resets every managed key in one request", config: config, sensitive: sensitive,
			responses: []response{{200, managedLive}, {200, `{}`}},
			wantCalls: []string{"GET /config", "PATCH /config"},
			wantPatch: `{"OTEL_EXPORTER_OTLP_HEADERS":null,"RETRY_INTERVAL_SECONDS":null,"TOPICS":null}`,
		},
		{
			name: "keys already unset are not sent", config: config,
			responses: []response{{200, `{"TOPICS":null,"RETRY_INTERVAL_SECONDS":"60"}`}, {200, `{}`}},
			wantCalls: []string{"GET /config", "PATCH /config"},
			wantPatch: `{"RETRY_INTERVAL_SECONDS":null}`,
		},
		{
			name: "nothing to reset sends no write", config: config,
			responses: []response{{200, `{"TOPICS":null,"RETRY_INTERVAL_SECONDS":null}`}},
			wantCalls: []string{"GET /config"},
		},
		{
			name: "no managed keys sends nothing", wantCalls: nil,
		},
		{
			name: "empty maps send nothing", config: map[string]string{}, sensitive: map[string]string{}, wantCalls: nil,
		},
		{
			name: "deleted project succeeds", config: config,
			responses: []response{{404, teamNotFound}},
			wantCalls: []string{"GET /config"},
		},
		{
			name: "project deleted before the reset succeeds", config: config,
			responses: []response{{200, managedLive}, {404, teamNotFound}},
			wantCalls: []string{"GET /config", "PATCH /config"},
			wantPatch: `{"RETRY_INTERVAL_SECONDS":null,"TOPICS":null}`,
		},
		{
			name: "project not provisioned fails", config: config,
			responses: []response{{409, notProvisioned}},
			wantCalls: []string{"GET /config"},
			wantError: "Outpost project is not ready",
		},
		{
			name: "rejected reset fails", config: config,
			responses: []response{{200, managedLive}, {422, `{"code":"UNPROCESSABLE_ENTITY","data":["OTEL_EXPORTER_OTLP_ENDPOINT requires OTEL_SERVICE_NAME"]}`}},
			wantCalls: []string{"GET /config", "PATCH /config"},
			wantError: "Error resetting Outpost configuration",
		},
		{
			name: "read error fails", config: config,
			responses: []response{{500, `boom`}},
			wantCalls: []string{"GET /config"},
			wantError: "Error reading Outpost configuration",
		},
		{
			name: "another project's key fails without a request", config: config,
			scope:     projectscope.Scope{KeyKind: projectscope.KeyKindProject, ProjectID: "tm_2"},
			wantCalls: nil,
			wantError: "Project not reachable",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fastPolling(t)
			api := &queuedAPI{responses: tc.responses}
			scope := tc.scope
			if scope == (projectscope.Scope{}) {
				scope = projectscope.Scope{KeyKind: projectscope.KeyKindOrganization}
			}
			r := &outpostConfigResource{client: sdkclient.Client{RawClient: api, Scope: scope}}
			req := resource.DeleteRequest{State: outpostConfigState(t, r, "tm_1", tc.config, tc.sensitive)}
			var resp resource.DeleteResponse

			r.Delete(t.Context(), req, &resp)

			if !reflect.DeepEqual(api.calls, tc.wantCalls) {
				t.Errorf("calls = %v, want %v", api.calls, tc.wantCalls)
			}
			if tc.wantPatch != "" && (len(api.bodies) < 2 || api.bodies[1] != tc.wantPatch) {
				t.Errorf("PATCH body = %v, want %s", api.bodies, tc.wantPatch)
			}
			switch {
			case tc.wantError == "" && resp.Diagnostics.HasError():
				t.Errorf("diagnostics = %v", resp.Diagnostics)
			case tc.wantError != "" && (!resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics[0].Summary(), tc.wantError)):
				t.Errorf("diagnostics = %v, want %q", resp.Diagnostics, tc.wantError)
			}
		})
	}
}
