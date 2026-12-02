package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"today/shared"
)

const defaultBaiduBaseURL = "https://api.map.baidu.com"

// BaiduClient proxies route duration and place search requests to Baidu Maps API with BD-09 coordinates.
type BaiduClient struct {
	ak      string
	baseURL string
	client  *http.Client
	store   *Store

	rateMu  sync.Mutex
	lastReq time.Time
}

// NewBaiduClient creates a Baidu Maps proxy client backed by Store for persistent route caching.
func NewBaiduClient(ak, baseURL string, store *Store) *BaiduClient {
	if baseURL == "" {
		baseURL = defaultBaiduBaseURL
	}
	return &BaiduClient{
		ak:      strings.TrimSpace(ak),
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 6 * time.Second},
		store:   store,
	}
}

func (b *BaiduClient) throttle(ctx context.Context) error {
	b.rateMu.Lock()
	defer b.rateMu.Unlock()
	const minGap = 340 * time.Millisecond // <= 3 QPS
	if wait := minGap - time.Since(b.lastReq); wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	b.lastReq = time.Now()
	return nil
}

// TravelMinutes implements shared.TravelQuerier using cached routes first, then Baidu transit/driving APIs.
func (b *BaiduClient) TravelMinutes(from, to shared.Coord) (int, bool) {
	if from.IsZero() || to.IsZero() {
		return 0, false
	}
	if from == to {
		return 0, true
	}
	if b.store != nil {
		if m, ok := b.store.GetRoute(from, to); ok {
			return m, true
		}
	}
	if b.ak == "" {
		return 0, false
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	for _, mode := range []string{"transit", "driving"} {
		if mins, ok := b.queryDirection(ctx, mode, from, to); ok {
			if b.store != nil {
				_ = b.store.SetRoute(from, to, mins)
			}
			return mins, true
		}
	}
	return 0, false
}

type baiduDirectionResp struct {
	Status int `json:"status"`
	Result struct {
		Routes []struct {
			Duration int `json:"duration"`
		} `json:"routes"`
	} `json:"result"`
}

func (b *BaiduClient) queryDirection(ctx context.Context, mode string, from, to shared.Coord) (int, bool) {
	if err := b.throttle(ctx); err != nil {
		return 0, false
	}
	q := url.Values{}
	q.Set("origin", fmt.Sprintf("%.6f,%.6f", from.Lat, from.Lng))
	q.Set("destination", fmt.Sprintf("%.6f,%.6f", to.Lat, to.Lng))
	q.Set("coord_type", "bd09ll")
	q.Set("ret_coordtype", "bd09ll")
	q.Set("ak", b.ak)

	endpoint := fmt.Sprintf("%s/directionlite/v1/%s?%s", b.baseURL, mode, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, false
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, false
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, false
	}

	var parsed baiduDirectionResp
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return 0, false
	}
	if parsed.Status != 0 || len(parsed.Result.Routes) == 0 {
		return 0, false
	}
	bestSec := parsed.Result.Routes[0].Duration
	for _, r := range parsed.Result.Routes[1:] {
		if r.Duration > 0 && (bestSec <= 0 || r.Duration < bestSec) {
			bestSec = r.Duration
		}
	}
	if bestSec <= 0 {
		return 0, false
	}
	mins := max((bestSec+30)/60, 1)
	return mins, true
}

type baiduPlaceResp struct {
	Status  int    `json:"status"`
	Message string `json:"message"`
	Results []struct {
		Name     string `json:"name"`
		Address  string `json:"address"`
		Location struct {
			Lat float64 `json:"lat"`
			Lng float64 `json:"lng"`
		} `json:"location"`
	} `json:"results"`
}

// SearchPlaces queries Baidu Map place search and returns BD-09 coordinates.
func (b *BaiduClient) SearchPlaces(ctx context.Context, query, region string) ([]shared.PlaceCandidate, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("query is required")
	}
	if b.ak == "" {
		return nil, errors.New("BAIDU_MAP_AK is not configured")
	}
	if err := b.throttle(ctx); err != nil {
		return nil, err
	}
	if strings.TrimSpace(region) == "" {
		region = "全国"
	}

	q := url.Values{}
	q.Set("query", query)
	q.Set("region", region)
	q.Set("output", "json")
	q.Set("ret_coordtype", "bd09ll")
	q.Set("page_size", "5")
	q.Set("ak", b.ak)

	endpoint := fmt.Sprintf("%s/place/v2/search?%s", b.baseURL, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, sanitizeNetErr(err)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, sanitizeNetErr(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("baidu place HTTP %d", resp.StatusCode)
	}

	var parsed baiduPlaceResp
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	if parsed.Status != 0 {
		return nil, fmt.Errorf("baidu place error %d: %s", parsed.Status, parsed.Message)
	}

	out := make([]shared.PlaceCandidate, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		if r.Name == "" || (r.Location.Lng == 0 && r.Location.Lat == 0) {
			continue
		}
		out = append(out, shared.PlaceCandidate{
			Name:    r.Name,
			Address: r.Address,
			Coord: shared.Coord{
				Lng: r.Location.Lng,
				Lat: r.Location.Lat,
			},
		})
	}
	return out, nil
}

func sanitizeNetErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("baidu request %s failed: %w", ue.Op, ue.Err)
	}
	return errors.New("baidu request failed")
}
