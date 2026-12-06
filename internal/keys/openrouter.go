package keys

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// OpenRouterURL answers questions about the key that asks
// (openrouter.ai/docs, "Get current API key": GET /api/v1/key).
const OpenRouterURL = "https://openrouter.ai/api/v1/key"

// ErrRejected means the provider does not accept the key.
var ErrRejected = errors.New("the provider does not accept this key")

// ErrOffline means kingo got no answer in time; the key may be fine.
var ErrOffline = errors.New("the provider did not answer")

// get asks url, with the header lines given in pairs (name, value); no
// answer is ErrOffline. The caller closes the body.
func get(ctx context.Context, client *http.Client, url string, header ...string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrOffline, errors.Unwrap(err))
	}
	return resp, nil
}

// CheckOpenRouter asks OpenRouter about a key and returns its credit.
// The key goes only into the Authorization header of this one request.
func CheckOpenRouter(ctx context.Context, client *http.Client, url, value string) (Credit, error) {
	resp, err := get(ctx, client, url, "Authorization", "Bearer "+value)
	if err != nil {
		return Credit{}, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return Credit{}, ErrRejected
	case resp.StatusCode != http.StatusOK:
		return Credit{}, fmt.Errorf("OpenRouter answered with the error %d", resp.StatusCode)
	}
	return parseOpenRouter(io.LimitReader(resp.Body, 1<<20))
}

// The fields kingo reads. A budget (effective_budget) is what a course key
// has: a weekly amount per person; without one, the key's own limit counts.
type openRouterKey struct {
	Data struct {
		Limit          *float64 `json:"limit"`
		LimitRemaining *float64 `json:"limit_remaining"`
		LimitReset     *string  `json:"limit_reset"`
		Usage          float64  `json:"usage"`
		Budget         *struct {
			LimitUSD     *float64 `json:"limit_usd"`
			RemainingUSD *float64 `json:"remaining_usd"`
			Reset        *string  `json:"reset_interval"`
			SpendUSD     float64  `json:"spend_usd"`
		} `json:"effective_budget"`
	} `json:"data"`
}

func parseOpenRouter(r io.Reader) (Credit, error) {
	var k openRouterKey
	if err := json.NewDecoder(r).Decode(&k); err != nil {
		return Credit{}, fmt.Errorf("OpenRouter's answer is not what kingo-pod expects: %w", err)
	}
	d := k.Data
	c := Credit{Known: true, Usage: d.Usage}
	if b := d.Budget; b != nil && b.LimitUSD != nil && b.RemainingUSD != nil {
		c.Limit, c.Remaining, c.Usage = *b.LimitUSD, *b.RemainingUSD, b.SpendUSD
		if b.Reset != nil {
			c.Reset = *b.Reset
		}
		return c, nil
	}
	if d.Limit != nil && d.LimitRemaining != nil {
		c.Limit, c.Remaining = *d.Limit, *d.LimitRemaining
		if d.LimitReset != nil {
			c.Reset = *d.LimitReset
		}
	}
	return c, nil
}
