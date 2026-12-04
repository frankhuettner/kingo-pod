package keys

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// AnthropicURL lists the models a key may use. Asking costs no tokens;
// kingo 1.4 checked Anthropic's keys so (claude_key_check, 19 Nov 2026).
const AnthropicURL = "https://api.anthropic.com/v1/models"

// ErrWorkspace means Anthropic wants to know the workspace of the key in
// each request, which Claude Code does not send (kingo 1.4: Anthropic
// answers 400 then).
var ErrWorkspace = errors.New("Anthropic wants the workspace of this key in each request. Make a key for one workspace on platform.claude.com (API keys), and put it in the place of this one")

// CheckAnthropic asks Anthropic whether it accepts a key. It shows no
// credit. The key goes only into the Authorization header of this one
// request, as nono puts it into Claude Code's.
func CheckAnthropic(ctx context.Context, client *http.Client, url, value string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+value)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrOffline, errors.Unwrap(err))
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrRejected
	case http.StatusBadRequest:
		return ErrWorkspace
	}
	return fmt.Errorf("Anthropic answered with the error %d", resp.StatusCode)
}
