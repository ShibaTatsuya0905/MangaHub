package grpcclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mangahub/internal/catalog"
)

type ListResult struct {
	Items  []catalog.Manga `json:"items"`
	Total  int             `json:"total"`
	Limit  int             `json:"limit"`
	Offset int             `json:"offset"`
}

type Client struct {
	baseURL    string
	httpClient *http.Client
}

func NewClient(addr string, timeout time.Duration) *Client {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		addr = "http://localhost:9090"
	}
	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	addr = strings.TrimRight(addr, "/")

	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Client{
		baseURL:    addr,
		httpClient: &http.Client{Timeout: timeout},
	}
}

func (c *Client) ListManga(ctx context.Context, query, genre, status string, limit, offset int) (ListResult, error) {
	u, err := url.Parse(c.baseURL + "/catalog/manga")
	if err != nil {
		return ListResult{}, err
	}

	params := u.Query()
	if strings.TrimSpace(query) != "" {
		params.Set("q", query)
	}
	if strings.TrimSpace(genre) != "" {
		params.Set("genre", genre)
	}
	if strings.TrimSpace(status) != "" {
		params.Set("status", status)
	}
	if limit > 0 {
		params.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		params.Set("offset", strconv.Itoa(offset))
	}
	u.RawQuery = params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ListResult{}, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ListResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ListResult{}, fmt.Errorf("catalog returned status %d", resp.StatusCode)
	}

	var out ListResult
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return ListResult{}, err
	}
	return out, nil
}

func (c *Client) GetManga(ctx context.Context, id string) (catalog.Manga, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return catalog.Manga{}, fmt.Errorf("missing manga id")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/catalog/manga/"+url.PathEscape(id), nil)
	if err != nil {
		return catalog.Manga{}, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return catalog.Manga{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return catalog.Manga{}, catalog.ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return catalog.Manga{}, fmt.Errorf("catalog returned status %d", resp.StatusCode)
	}

	var m catalog.Manga
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		return catalog.Manga{}, err
	}
	return m, nil
}
