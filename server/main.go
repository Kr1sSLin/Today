package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"today/shared"
)

type healthResponse struct {
	Status    string `json:"status"`
	App       string `json:"app"`
	Milestone string `json:"milestone"`
}

type serverDeps struct {
	store *Store
	auth  *TokenAuth
	baidu *BaiduClient
	loc   *time.Location
	nowFn func() time.Time
}

func defaultLocation() *time.Location {
	if tz := strings.TrimSpace(os.Getenv("TODAY_TZ")); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("UTC+8", 8*3600)
}

func newHandler(deps ...serverDeps) http.Handler {
	var d serverDeps
	if len(deps) > 0 {
		d = deps[0]
	}
	if d.loc == nil {
		d.loc = defaultLocation()
	}
	if d.nowFn == nil {
		d.nowFn = time.Now
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, healthResponse{
			Status:    "ok",
			App:       shared.AppName,
			Milestone: shared.Milestone,
		})
	})

	requireAuth := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if d.auth == nil || !d.auth.Valid(extractBearer(r)) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("POST /sync", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.store == nil {
			http.Error(w, "store unavailable", http.StatusServiceUnavailable)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		var req shared.SyncRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid sync JSON", http.StatusBadRequest)
			return
		}
		now := d.nowFn().In(d.loc)
		resp, err := d.store.Sync(now, req, d.baidu)
		if err != nil {
			var bad ErrBadSyncInput
			if errors.As(err, &bad) {
				http.Error(w, bad.Error(), http.StatusBadRequest)
				return
			}
			http.Error(w, "sync failed", http.StatusInternalServerError)
			return
		}
		writeJSON(w, resp)
	}))

	mux.HandleFunc("GET /map/place", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.baidu == nil {
			http.Error(w, "map proxy unavailable", http.StatusServiceUnavailable)
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if q == "" {
			http.Error(w, "q is required", http.StatusBadRequest)
			return
		}
		region := r.URL.Query().Get("region")
		candidates, err := d.baidu.SearchPlaces(r.Context(), q, region)
		if err != nil {
			http.Error(w, "baidu place lookup failed", http.StatusBadGateway)
			return
		}
		writeJSON(w, candidates)
	}))

	mux.HandleFunc("GET /map/route", requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if d.baidu == nil {
			http.Error(w, "map proxy unavailable", http.StatusServiceUnavailable)
			return
		}
		from, err1 := parseQueryCoord(r, "fromLng", "fromLat")
		to, err2 := parseQueryCoord(r, "toLng", "toLat")
		if err1 != nil || err2 != nil || from.IsZero() || to.IsZero() {
			http.Error(w, "valid BD-09 coordinates required", http.StatusBadRequest)
			return
		}
		mins, ok := d.baidu.TravelMinutes(from, to)
		writeJSON(w, struct {
			Minutes int  `json:"minutes"`
			Known   bool `json:"known"`
		}{Minutes: mins, Known: ok})
	}))

	return mux
}

func extractBearer(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(auth[len(prefix):])
}

func parseQueryCoord(r *http.Request, lngKey, latKey string) (shared.Coord, error) {
	lng, err := strconv.ParseFloat(r.URL.Query().Get(lngKey), 64)
	if err != nil {
		return shared.Coord{}, err
	}
	lat, err := strconv.ParseFloat(r.URL.Query().Get(latKey), 64)
	if err != nil {
		return shared.Coord{}, err
	}
	return shared.Coord{Lng: lng, Lat: lat}, nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write JSON response: %v", err)
	}
}

func runTokenCLI(dataDir string, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: server token <add [label] | list>")
	}
	switch args[0] {
	case "add":
		label := ""
		if len(args) > 1 {
			label = strings.Join(args[1:], " ")
		}
		token, err := AddToken(dataDir, label)
		if err != nil {
			return err
		}
		fmt.Println(token)
		return nil
	case "list":
		entries, err := ListTokens(dataDir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			prefix := e.Token
			if len(prefix) > 8 {
				prefix = prefix[:8] + "..."
			}
			fmt.Printf("line %d: %s (%s)\n", e.LineIndex, prefix, e.Comment)
		}
		return nil
	default:
		return fmt.Errorf("unknown token subcommand %q", args[0])
	}
}

func main() {
	dataDir := os.Getenv("TODAY_DATA_DIR")
	if dataDir == "" {
		dataDir = "./data"
	}

	if len(os.Args) > 1 && os.Args[1] == "token" {
		if err := runTokenCLI(dataDir, os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}

	store, err := OpenStore(dataDir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	auth := NewTokenAuth(dataDir)
	baidu := NewBaiduClient(os.Getenv("BAIDU_MAP_AK"), os.Getenv("BAIDU_MAP_BASE"), store)

	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           newHandler(serverDeps{store: store, auth: auth, baidu: baidu, loc: defaultLocation()}),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
