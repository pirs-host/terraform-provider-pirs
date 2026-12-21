package client

import (
	"context"
	"errors"
)

type Membership struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	IP    string `json:"ip"`
	State string `json:"state"`
}

// ListServers reads the account in one request. A missing collection must
// never masquerade as an empty account in downstream for_each expressions.
func (c *Client) ListServers(ctx context.Context) ([]Server, error) {
	var response struct {
		Servers []Server `json:"servers"`
	}
	if err := c.do(ctx, "GET", "/servers", nil, &response, ""); err != nil {
		return nil, err
	}
	if response.Servers == nil {
		return nil, errors.New("PIRS API: missing servers array in GET /servers")
	}
	seen := make(map[string]bool)
	for _, s := range response.Servers {
		if s.ID == "" || seen[s.ID] {
			return nil, errors.New("PIRS API: missing or repeated server ID in GET /servers")
		}
		seen[s.ID] = true
	}
	return response.Servers, nil
}
