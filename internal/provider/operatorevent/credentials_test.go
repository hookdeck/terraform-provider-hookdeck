package operatorevent

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"terraform-provider-hookdeck/internal/sdkclient"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func ptr(s string) *string { return &s }

func TestCredentialsPatch(t *testing.T) {
	tests := []struct {
		name       string
		configured map[string]string
		managed    []string
		live       map[string]string
		want       map[string]*string
	}{
		{
			name:       "nothing to change",
			configured: map[string]string{"secret": "s"},
			managed:    []string{"secret"},
			live:       map[string]string{"secret": "s"},
		},
		{
			name:       "new and changed keys are sent",
			configured: map[string]string{"secret": "s2", "custom_headers": "{}"},
			managed:    []string{"secret"},
			live:       map[string]string{"secret": "s"},
			want:       map[string]*string{"secret": ptr("s2"), "custom_headers": ptr("{}")},
		},
		{
			name:       "a managed key no longer configured is removed",
			configured: map[string]string{"secret": "s"},
			managed:    []string{"secret", "custom_headers"},
			live:       map[string]string{"secret": "s", "custom_headers": "{}"},
			want:       map[string]*string{"custom_headers": nil},
		},
		{
			name:       "a key the API added is left alone",
			configured: map[string]string{"custom_headers": "{}"},
			managed:    []string{"custom_headers"},
			live:       map[string]string{"secret": "generated", "custom_headers": "{}"},
		},
		{
			name:    "a managed key already gone is not sent",
			managed: []string{"custom_headers"},
			live:    map[string]string{"secret": "s"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := credentialsPatch(tt.configured, tt.managed, tt.live); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("credentialsPatch() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestKeepManaged(t *testing.T) {
	strings := func(m map[string]string) types.Map {
		elements := map[string]attr.Value{}
		for k, v := range m {
			elements[k] = types.StringValue(v)
		}
		return types.MapValueMust(types.StringType, elements)
	}
	prior := strings(map[string]string{"custom_headers": `{"a":"b"}`, "secret": "old"})
	live := strings(map[string]string{"custom_headers": `{"a":"********"}`, "secret": "new"})

	got := keepManaged(prior, live, []string{"custom_headers"})
	want := strings(map[string]string{"custom_headers": `{"a":"b"}`, "secret": "new"})
	if !got.Equal(want) {
		t.Errorf("keepManaged() = %v, want %v", got, want)
	}
	if got := keepManaged(prior, live, nil); !got.Equal(live) {
		t.Errorf("keepManaged() with nothing managed = %v, want the live value", got)
	}
	if got := keepManaged(types.MapNull(types.StringType), live, []string{"secret"}); !got.Equal(live) {
		t.Errorf("keepManaged() with no prior state = %v, want the live value", got)
	}
}

func TestRetryLocked(t *testing.T) {
	old := lockRetryDelay
	lockRetryDelay = time.Millisecond
	t.Cleanup(func() { lockRetryDelay = old })
	locked := &sdkclient.APIError{Status: http.StatusConflict, Body: `{"code":"OUTPOST_CONFIG_LOCKED"}`}

	calls := 0
	err := retryLocked(context.Background(), func() error {
		calls++
		if calls < 3 {
			return locked
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Errorf("retryLocked() = %v after %d calls, want nil after 3", err, calls)
	}

	calls = 0
	err = retryLocked(context.Background(), func() error { calls++; return locked })
	if !errors.Is(err, locked) || calls != lockRetries+1 {
		t.Errorf("retryLocked() = %v after %d calls, want the lock error after %d", err, calls, lockRetries+1)
	}

	calls = 0
	other := &sdkclient.APIError{Status: http.StatusConflict, Body: `{"code":"OUTPOST_NOT_PROVISIONED"}`}
	if err := retryLocked(context.Background(), func() error { calls++; return other }); !errors.Is(err, other) || calls != 1 {
		t.Errorf("retryLocked() = %v after %d calls, want the error after 1", err, calls)
	}
}
