package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

//go:embed all:ui/dist
var embeddedUIFS embed.FS

type WebServer struct {
	cfg                Config
	logger             *RingLogger
	state              *AppState
	server             *http.Server
	uiRoot             fs.FS
	pairFunc           func(ski, name string) error
	chargeFunc         func(active bool) BridgeTelemetry
	victronControlFunc func(enabled bool) BridgeTelemetry
	eebusPhasesFunc    func(phases []string) (BridgeTelemetry, []string, error)
	sessionsFunc       func() []ChargingSession
	sessionDeleteFunc  func(id string) bool
	volvoOAuthStatusFn func() VolvoOAuthStatus
	volvoOAuthURLFn    func(redirectURI string) (string, string, error)
	volvoOAuthExchFn   func(ctx context.Context, code, redirectURI, state string) error
	volvoTokenSaveFn   func(token string) error
	volvoTokenClearFn  func() error
	volvoPollNowFn     func()
	teslaOAuthStatusFn func() VolvoOAuthStatus
	teslaOAuthURLFn    func(redirectURI string) (string, string, error)
	teslaOAuthExchFn   func(ctx context.Context, code, redirectURI, state string) error
	teslaTokenSaveFn   func(token string) error
	teslaTokenClearFn  func() error
	teslaPollNowFn     func()
}

func (ws *WebServer) SetTeslaPollNowHandler(fn func()) {
	ws.teslaPollNowFn = fn
}

func (ws *WebServer) SetTeslaTokenHandler(fn func(token string) error) {
	ws.teslaTokenSaveFn = fn
}

func (ws *WebServer) SetTeslaTokenClearHandler(fn func() error) {
	ws.teslaTokenClearFn = fn
}

func (ws *WebServer) SetTeslaOAuthHandlers(
	statusFn func() VolvoOAuthStatus,
	urlFn func(redirectURI string) (string, string, error),
	exchangeFn func(ctx context.Context, code, redirectURI, state string) error,
) {
	ws.teslaOAuthStatusFn = statusFn
	ws.teslaOAuthURLFn = urlFn
	ws.teslaOAuthExchFn = exchangeFn
}

func (ws *WebServer) SetVolvoPollNowHandler(fn func()) {
	ws.volvoPollNowFn = fn
}

func (ws *WebServer) SetVolvoTokenHandler(fn func(token string) error) {
	ws.volvoTokenSaveFn = fn
}

func (ws *WebServer) SetVolvoTokenClearHandler(fn func() error) {
	ws.volvoTokenClearFn = fn
}

func (ws *WebServer) SetVolvoOAuthHandlers(
	statusFn func() VolvoOAuthStatus,
	urlFn func(redirectURI string) (string, string, error),
	exchangeFn func(ctx context.Context, code, redirectURI, state string) error,
) {
	ws.volvoOAuthStatusFn = statusFn
	ws.volvoOAuthURLFn = urlFn
	ws.volvoOAuthExchFn = exchangeFn
}

func (ws *WebServer) SetPairHandler(fn func(ski, name string) error) {
	ws.pairFunc = fn
}

func (ws *WebServer) SetChargeHandler(fn func(active bool) BridgeTelemetry) {
	ws.chargeFunc = fn
}

func (ws *WebServer) SetVictronControlHandler(fn func(enabled bool) BridgeTelemetry) {
	ws.victronControlFunc = fn
}

func (ws *WebServer) SetEEBUSPhasesHandler(fn func(phases []string) (BridgeTelemetry, []string, error)) {
	ws.eebusPhasesFunc = fn
}

func (ws *WebServer) SetSessionsHandler(fn func() []ChargingSession) {
	ws.sessionsFunc = fn
}

func (ws *WebServer) SetSessionDeleteHandler(fn func(id string) bool) {
	ws.sessionDeleteFunc = fn
}

func NewWebServer(cfg Config, logger *RingLogger, state *AppState) (*WebServer, error) {
	sub, err := fs.Sub(embeddedUIFS, "ui/dist")
	if err != nil {
		return nil, fmt.Errorf("load embedded UI filesystem: %w", err)
	}

	ws := &WebServer{
		cfg:    cfg,
		logger: logger,
		state:  state,
		uiRoot: sub,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", ws.handleHealth)
	mux.HandleFunc("GET /api/status", ws.handleStatus)
	mux.HandleFunc("GET /api/logs", ws.handleLogs)
	mux.HandleFunc("GET /api/logs/stream", ws.handleLogsStream)
	mux.HandleFunc("POST /api/eebus/pair", ws.handlePair)
	mux.HandleFunc("POST /api/eebus/phases", ws.handleEEBUSPhases)
	mux.HandleFunc("POST /api/charge", ws.handleCharge)
	mux.HandleFunc("POST /api/control/victron", ws.handleVictronControl)
	mux.HandleFunc("GET /api/sessions", ws.handleSessions)
	mux.HandleFunc("DELETE /api/sessions/{id}", ws.handleSessionDelete)
	mux.HandleFunc("GET /api/volvo/oauth/status", ws.handleVolvoOAuthStatus)
	mux.HandleFunc("GET /api/volvo/oauth/url", ws.handleVolvoOAuthURL)
	mux.HandleFunc("POST /api/volvo/oauth/exchange", ws.handleVolvoOAuthExchange)
	mux.HandleFunc("POST /api/volvo/token", ws.handleVolvoDirectToken)
	mux.HandleFunc("DELETE /api/volvo/token", ws.handleVolvoClearToken)
	mux.HandleFunc("POST /api/volvo/poll", ws.handleVolvoPollNow)
	mux.HandleFunc("GET /api/tesla/oauth/status", ws.handleTeslaOAuthStatus)
	mux.HandleFunc("GET /api/tesla/oauth/url", ws.handleTeslaOAuthURL)
	mux.HandleFunc("POST /api/tesla/oauth/exchange", ws.handleTeslaOAuthExchange)
	mux.HandleFunc("POST /api/tesla/token", ws.handleTeslaDirectToken)
	mux.HandleFunc("DELETE /api/tesla/token", ws.handleTeslaClearToken)
	mux.HandleFunc("POST /api/tesla/poll", ws.handleTeslaPollNow)
	mux.Handle("/", ws.handleStatic())

	ws.server = &http.Server{
		Addr:              fmt.Sprintf("0.0.0.0:%d", cfg.WebPort),
		Handler:           ws.securityMiddleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      0, // Required so SSE streams stay open indefinitely
		IdleTimeout:       120 * time.Second,
	}

	return ws, nil
}

// securityMiddleware sets safe HTTP headers (preserving HAOS Ingress iframe
// support) and restricts access to loopback + HAOS Ingress proxy (172.30.32.2)
// when running inside Home Assistant OS Supervisor.
func (ws *WebServer) securityMiddleware(next http.Handler) http.Handler {
	inHAOS := strings.TrimSpace(os.Getenv("SUPERVISOR_TOKEN")) != ""
	allowLAN := strings.EqualFold(strings.TrimSpace(os.Getenv("WEB_ALLOW_LAN")), "true")
	restrictToIngress := inHAOS && !allowLAN

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")

		if restrictToIngress && r.URL.Path != "/api/health" {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			ip := net.ParseIP(host)
			allowed := ip != nil && (ip.IsLoopback() || ip.String() == "172.30.32.2")
			if !allowed {
				ws.logger.Warnf("web", "Blocked direct LAN request from %s to %s (use Home Assistant Ingress)", host, r.URL.Path)
				writeJSON(w, http.StatusForbidden, map[string]string{
					"error": "Direct LAN access disabled under Home Assistant OS; open via Ingress",
				})
				return
			}
		}

		// Block cross-site "simple" requests (text/plain forms) from hitting JSON APIs.
		if strings.HasPrefix(r.URL.Path, "/api/") && r.ContentLength != 0 &&
			(r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch) {
			mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if mt != "application/json" {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Content-Type must be application/json"})
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (ws *WebServer) Start() error {
	ln, err := net.Listen("tcp4", ws.server.Addr)
	if err != nil {
		return fmt.Errorf("listen web server on %s: %w", ws.server.Addr, err)
	}
	ws.logger.Infof("web", "Web UI and API listening on http://%s", ws.server.Addr)

	go func() {
		if err := ws.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			ws.logger.Errorf("web", "HTTP server error: %v", err)
		}
	}()
	return nil
}

func (ws *WebServer) Shutdown(ctx context.Context) error {
	if ws.server == nil {
		return nil
	}
	ws.logger.Infof("web", "Shutting down web server")
	return ws.server.Shutdown(ctx)
}

func writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}

func (ws *WebServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (ws *WebServer) handlePair(w http.ResponseWriter, r *http.Request) {
	if ws.pairFunc == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "pairing handler unavailable"})
		return
	}

	var req struct {
		SKI  string `json:"ski"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	normalizedSKI := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(req.SKI), " ", ""))
	if normalizedSKI == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ski is required"})
		return
	}

	if err := ws.pairFunc(normalizedSKI, strings.TrimSpace(req.Name)); err != nil {
		ws.logger.Warnf("web", "Failed to initiate pairing for %s: %v", normalizedSKI, err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status": "pairing_initiated",
		"ski":    normalizedSKI,
	})
}

func (ws *WebServer) handleCharge(w http.ResponseWriter, r *http.Request) {
	if ws.chargeFunc == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "charge handler unavailable"})
		return
	}

	var req struct {
		Active *bool `json:"active"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	if req.Active == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing field: active"})
		return
	}

	t := ws.chargeFunc(*req.Active)
	writeJSON(w, http.StatusOK, map[string]any{
		"manual_home_charge": t.ManualHomeCharge,
		"telemetry":          t,
	})
}

func (ws *WebServer) handleVictronControl(w http.ResponseWriter, r *http.Request) {
	if ws.victronControlFunc == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "victron control handler unavailable"})
		return
	}

	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	if req.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing field: enabled"})
		return
	}

	t := ws.victronControlFunc(*req.Enabled)
	writeJSON(w, http.StatusOK, map[string]any{
		"victron_control_enabled": t.VictronControlEnabled,
		"telemetry":               t,
	})
}

func (ws *WebServer) handleEEBUSPhases(w http.ResponseWriter, r *http.Request) {
	if ws.eebusPhasesFunc == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "phases handler unavailable"})
		return
	}

	var req struct {
		Phases []string `json:"phases"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if len(req.Phases) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "phases must include at least one of L1, L2, or L3"})
		return
	}

	t, normalized, err := ws.eebusPhasesFunc(req.Phases)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"active_phases": normalized,
		"telemetry":     t,
	})
}

func (ws *WebServer) handleSessions(w http.ResponseWriter, r *http.Request) {
	list := []ChargingSession{}
	if ws.sessionsFunc != nil {
		list = ws.sessionsFunc()
	}

	q := r.URL.Query()
	year := 0
	if rawYear := strings.TrimSpace(q.Get("year")); rawYear != "" {
		parsed, err := strconv.Atoi(rawYear)
		if err != nil || parsed < 1970 || parsed > 9999 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid year parameter (expected 1970..9999)"})
			return
		}
		year = parsed
	}
	month := 0
	if rawMonth := strings.TrimSpace(q.Get("month")); rawMonth != "" {
		parsed, err := strconv.Atoi(rawMonth)
		if err != nil || parsed < 1 || parsed > 12 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid month parameter (expected 1..12)"})
			return
		}
		month = parsed
	}
	tz := time.Local
	if rawTZ := strings.TrimSpace(q.Get("tz")); rawTZ != "" {
		loaded, err := time.LoadLocation(rawTZ)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid tz parameter (expected IANA timezone name)"})
			return
		}
		tz = loaded
	}
	location := q.Get("location")
	filtered := FilterSessionsInLocation(list, year, month, location, tz)

	if strings.EqualFold(strings.TrimSpace(q.Get("format")), "csv") {
		csvData := SessionsToCSV(filtered)
		filename := "charging-sessions.csv"
		if year > 0 && month > 0 {
			filename = fmt.Sprintf("charging-sessions-%04d-%02d.csv", year, month)
		} else if year > 0 {
			filename = fmt.Sprintf("charging-sessions-%04d.csv", year)
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(csvData)
		return
	}

	writeJSON(w, http.StatusOK, filtered)
}

func (ws *WebServer) handleSessionDelete(w http.ResponseWriter, r *http.Request) {
	if ws.sessionDeleteFunc == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "session delete handler unavailable"})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "session id is required"})
		return
	}
	if !ws.sessionDeleteFunc(id) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "deleted",
		"id":     id,
	})
}

func (ws *WebServer) handleVolvoOAuthStatus(w http.ResponseWriter, r *http.Request) {
	if ws.volvoOAuthStatusFn == nil {
		writeJSON(w, http.StatusOK, VolvoOAuthStatus{
			AuthEndpoint: "https://auth.volvocars.com/realms/volvocars/protocol/openid-connect/auth",
			Scopes:       defaultVolvoOAuthScopes,
		})
		return
	}
	writeJSON(w, http.StatusOK, ws.volvoOAuthStatusFn())
}

func (ws *WebServer) handleVolvoOAuthURL(w http.ResponseWriter, r *http.Request) {
	if ws.volvoOAuthURLFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Volvo OAuth2 helper unavailable (set volvo_client_id and volvo_client_secret first)"})
		return
	}
	redirectURI := strings.TrimSpace(r.URL.Query().Get("redirect_uri"))
	authURL, state, err := ws.volvoOAuthURLFn(redirectURI)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"auth_url": authURL,
		"state":    state,
	})
}

func (ws *WebServer) handleVolvoOAuthExchange(w http.ResponseWriter, r *http.Request) {
	if ws.volvoOAuthExchFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Volvo OAuth2 helper unavailable (set volvo_client_id and volvo_client_secret first)"})
		return
	}
	var req struct {
		Code        string `json:"code"`
		RedirectURI string `json:"redirect_uri"`
		State       string `json:"state"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := ws.volvoOAuthExchFn(ctx, req.Code, req.RedirectURI, req.State); err != nil {
		ws.logger.Warnf("volvo", "OAuth2 code exchange failed: %v", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	status := VolvoOAuthStatus{}
	if ws.volvoOAuthStatusFn != nil {
		status = ws.volvoOAuthStatusFn()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "connected",
		"oauth":  status,
	})
}

func (ws *WebServer) handleVolvoDirectToken(w http.ResponseWriter, r *http.Request) {
	if ws.volvoTokenSaveFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Volvo token handler unavailable (enable Volvo and set volvo_vin + volvo_api_key)"})
		return
	}
	var req struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if err := ws.volvoTokenSaveFn(req.AccessToken); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	status := VolvoOAuthStatus{}
	if ws.volvoOAuthStatusFn != nil {
		status = ws.volvoOAuthStatusFn()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "token_saved",
		"oauth":  status,
	})
}

func (ws *WebServer) handleVolvoClearToken(w http.ResponseWriter, r *http.Request) {
	if ws.volvoTokenClearFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Volvo token handler unavailable"})
		return
	}
	if err := ws.volvoTokenClearFn(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	status := VolvoOAuthStatus{}
	if ws.volvoOAuthStatusFn != nil {
		status = ws.volvoOAuthStatusFn()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "cleared",
		"oauth":  status,
	})
}

func (ws *WebServer) handleVolvoPollNow(w http.ResponseWriter, r *http.Request) {
	if ws.volvoPollNowFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Car poller is not active"})
		return
	}
	ws.volvoPollNowFn()
	writeJSON(w, http.StatusOK, map[string]string{"status": "poll_triggered"})
}

func (ws *WebServer) handleTeslaOAuthStatus(w http.ResponseWriter, r *http.Request) {
	if ws.teslaOAuthStatusFn == nil {
		writeJSON(w, http.StatusOK, VolvoOAuthStatus{
			AuthEndpoint: defaultTeslaAuthURL,
			Scopes:       defaultTeslaOAuthScopes,
		})
		return
	}
	writeJSON(w, http.StatusOK, ws.teslaOAuthStatusFn())
}

func (ws *WebServer) handleTeslaOAuthURL(w http.ResponseWriter, r *http.Request) {
	if ws.teslaOAuthURLFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Tesla OAuth2 helper unavailable (set tesla_client_id and tesla_client_secret first)"})
		return
	}
	redirectURI := strings.TrimSpace(r.URL.Query().Get("redirect_uri"))
	authURL, state, err := ws.teslaOAuthURLFn(redirectURI)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"auth_url": authURL,
		"state":    state,
	})
}

func (ws *WebServer) handleTeslaOAuthExchange(w http.ResponseWriter, r *http.Request) {
	if ws.teslaOAuthExchFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Tesla OAuth2 helper unavailable (set tesla_client_id and tesla_client_secret first)"})
		return
	}
	var req struct {
		Code        string `json:"code"`
		RedirectURI string `json:"redirect_uri"`
		State       string `json:"state"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := ws.teslaOAuthExchFn(ctx, req.Code, req.RedirectURI, req.State); err != nil {
		ws.logger.Warnf("tesla", "OAuth2 code exchange failed: %v", err)
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	status := VolvoOAuthStatus{}
	if ws.teslaOAuthStatusFn != nil {
		status = ws.teslaOAuthStatusFn()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "connected",
		"oauth":  status,
	})
}

func (ws *WebServer) handleTeslaDirectToken(w http.ResponseWriter, r *http.Request) {
	if ws.teslaTokenSaveFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Tesla token handler unavailable (enable Tesla and set tesla_vin)"})
		return
	}
	var req struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	if err := ws.teslaTokenSaveFn(req.AccessToken); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	status := VolvoOAuthStatus{}
	if ws.teslaOAuthStatusFn != nil {
		status = ws.teslaOAuthStatusFn()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "token_saved",
		"oauth":  status,
	})
}

func (ws *WebServer) handleTeslaClearToken(w http.ResponseWriter, r *http.Request) {
	if ws.teslaTokenClearFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Tesla token handler unavailable"})
		return
	}
	if err := ws.teslaTokenClearFn(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	status := VolvoOAuthStatus{}
	if ws.teslaOAuthStatusFn != nil {
		status = ws.teslaOAuthStatusFn()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "cleared",
		"oauth":  status,
	})
}

func (ws *WebServer) handleTeslaPollNow(w http.ResponseWriter, r *http.Request) {
	if ws.teslaPollNowFn == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Tesla poller is not active"})
		return
	}
	ws.teslaPollNowFn()
	writeJSON(w, http.StatusOK, map[string]string{"status": "poll_triggered"})
}

func (ws *WebServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, ws.state.Snapshot())
}

func (ws *WebServer) handleLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := MaxLogBufferSize
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	entries := ws.logger.Recent(limit, q.Get("level"), q.Get("module"))
	writeJSON(w, http.StatusOK, entries)
}

func (ws *WebServer) handleLogsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	q := r.URL.Query()
	levelFilter := strings.ToUpper(strings.TrimSpace(q.Get("level")))
	if levelFilter == "ALL" {
		levelFilter = ""
	}
	moduleFilter := strings.ToLower(strings.TrimSpace(q.Get("module")))
	if moduleFilter == "all" {
		moduleFilter = ""
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, cancel := ws.logger.Subscribe()
	if ch == nil {
		http.Error(w, "too many live log subscribers", http.StatusServiceUnavailable)
		return
	}
	defer cancel()

	var lastID uint64
	recent := ws.logger.Recent(MaxLogBufferSize, levelFilter, moduleFilter)
	for _, entry := range recent {
		if entry.ID > lastID {
			lastID = entry.ID
		}
		if !writeSSEEntry(w, entry) {
			return
		}
	}
	flusher.Flush()

	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case entry := <-ch:
			if entry.ID <= lastID {
				continue
			}
			if levelFilter != "" && entry.Level != levelFilter {
				continue
			}
			if moduleFilter != "" && strings.ToLower(entry.Module) != moduleFilter {
				continue
			}
			lastID = entry.ID
			if !writeSSEEntry(w, entry) {
				return
			}
			flusher.Flush()
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeSSEEntry(w http.ResponseWriter, entry LogEntry) bool {
	encoded, err := json.Marshal(entry)
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "event: log\ndata: %s\n\n", encoded); err != nil {
		return false
	}
	return true
}

func (ws *WebServer) handleStatic() http.Handler {
	fileServer := http.FileServer(http.FS(ws.uiRoot))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}

		cleanPath := strings.TrimPrefix(r.URL.Path, "/")
		if cleanPath == "" {
			cleanPath = "index.html"
		}

		if info, err := fs.Stat(ws.uiRoot, cleanPath); err == nil && !info.IsDir() {
			fileServer.ServeHTTP(w, r)
			return
		}

		indexBytes, err := fs.ReadFile(ws.uiRoot, "index.html")
		if err != nil {
			http.Error(w, "embedded UI unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	})
}
