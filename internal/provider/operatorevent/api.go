// Package operatorevent implements the hookdeck_outpost_operator_event_destination
// resource: a destination that receives an Outpost project's operator events.
package operatorevent

import (
	"context"
	"net/http"
	"time"

	"terraform-provider-hookdeck/internal/sdkclient"
)

const (
	destinationsPath = "/operator-events/destinations"

	// Every write to an operator event destination also updates the
	// project's Outpost configuration, which another write may hold.
	codeConfigLocked = "OUTPOST_CONFIG_LOCKED"
	lockRetries      = 3
)

var lockRetryDelay = 5 * time.Second

// destination is an operator event destination as the API returns it.
type destination struct {
	ID          string            `json:"id"`
	TenantID    string            `json:"tenant_id"`
	Type        string            `json:"type"`
	Topics      []string          `json:"topics"`
	Config      map[string]string `json:"config"`
	Credentials map[string]string `json:"credentials"`
	Target      string            `json:"target"`
	CreatedAt   string            `json:"created_at"`
	UpdatedAt   string            `json:"updated_at"`
	DisabledAt  *string           `json:"disabled_at"`
}

// createBody is the POST body.
type createBody struct {
	Type        string            `json:"type"`
	Topics      []string          `json:"topics"`
	Config      map[string]string `json:"config"`
	Credentials map[string]string `json:"credentials,omitempty"`
}

// updateBody is the PATCH body. config and credentials are merge patches: a
// null value removes the key.
type updateBody struct {
	Topics      []string           `json:"topics,omitempty"`
	Config      map[string]*string `json:"config,omitempty"`
	Credentials map[string]*string `json:"credentials,omitempty"`
}

func destinationPath(id string) string {
	return destinationsPath + "/" + id
}

func getDestination(ctx context.Context, api sdkclient.Client, id string) (*destination, error) {
	var out destination
	if err := api.Do(ctx, http.MethodGet, destinationPath(id), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// createDestination is never sent twice: a destination the API created before
// failing would be created again.
func createDestination(ctx context.Context, api sdkclient.Client, body createBody) (*destination, error) {
	var out destination
	if err := api.Do(ctx, http.MethodPost, destinationsPath, body, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// updateDestination sends a PATCH. The caller reads the destination back.
func updateDestination(ctx context.Context, api sdkclient.Client, id string, body updateBody) error {
	return retryLocked(ctx, func() error {
		return api.Do(ctx, http.MethodPatch, destinationPath(id), body, nil, nil)
	})
}

func deleteDestination(ctx context.Context, api sdkclient.Client, id string) error {
	return retryLocked(ctx, func() error {
		err := api.Do(ctx, http.MethodDelete, destinationPath(id), nil, nil, nil)
		if sdkclient.IsGone(err) {
			return nil
		}
		return err
	})
}

// retryLocked sends a request again while another write holds the project's
// configuration. The API changes the destination before it takes the lock, so
// only requests with absolute values go through here; a delete that gets 404
// counts as done.
func retryLocked(ctx context.Context, send func() error) error {
	for attempt := 0; ; attempt++ {
		err := send()
		if err == nil || attempt >= lockRetries || !sdkclient.IsCode(err, http.StatusConflict, codeConfigLocked) {
			return err
		}
		timer := time.NewTimer(lockRetryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
