package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"homelab-agent/internal/dae"
	"homelab-agent/internal/httpx"
)

type daeRoutes struct{ a *Agent }

func (h daeRoutes) register(mux *http.ServeMux) {
	mux.HandleFunc("/api/v1/dae/status", h.handleDAEStatus)
	mux.HandleFunc("/api/v1/dae/action", h.handleDAEAction)
}

func (h daeRoutes) clientCfg() dae.Config {
	return dae.Config{
		BaseURL:    h.a.life.cfg.MihomoURL,
		Secret:     h.a.life.cfg.MihomoSecret,
		HTTPClient: h.a.life.httpClient,
	}
}

func (h daeRoutes) handleDAEStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, httpx.CodeMethodNotAllowed, "method not allowed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	raw, code, err := dae.FetchStatus(ctx, h.clientCfg())
	if err != nil {
		writeAPIError(w, http.StatusBadGateway, httpx.CodeUpstreamError, "DAE 控制接口暂不可达")
		return
	}
	if code == http.StatusNotFound {
		writeAPIError(w, http.StatusServiceUnavailable, httpx.CodeUnavailable, "当前代理内核未启用 DAE 控制接口")
		return
	}
	if code < 200 || code >= 300 {
		writeAPIError(w, http.StatusBadGateway, httpx.CodeUpstreamError, "DAE 控制接口暂不可达")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (h daeRoutes) handleDAEAction(w http.ResponseWriter, r *http.Request) {
	a := h.a
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, httpx.CodeMethodNotAllowed, "method not allowed")
		return
	}
	var body struct {
		Action string `json:"action"`
	}
	if err := decodeJSONBody(w, r, &body, 4096); err != nil {
		writeDecodeJSONError(w, err, "bad json")
		return
	}
	action := strings.TrimSpace(body.Action)
	if !dae.AllowedActions(action) {
		writeAPIError(w, http.StatusBadRequest, httpx.CodeBadRequest, "invalid action")
		return
	}
	if action != "validate" && !a.confirmed(r, "dae-op", action) {
		writeAPIError(w, http.StatusPreconditionRequired, httpx.CodeConfirmRequired, "需要二次确认")
		return
	}
	timeout := 30 * time.Second
	if action == "update_subs" || action == "update_geodata" {
		timeout = 120 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	raw, code, err := dae.RunAction(ctx, h.clientCfg(), action)
	if err != nil {
		a.recordAudit("operation", "warn", "DAE 执行操作失败: "+action, map[string]string{
			"action": action, "error": err.Error(), "client": requestClientIP(r),
		})
		writeAPIError(w, http.StatusBadGateway, httpx.CodeUpstreamError, "DAE 操作执行失败")
		return
	}
	var parsed map[string]any
	ok := code >= 200 && code < 300
	if json.Unmarshal(raw, &parsed) == nil {
		if b, has := parsed["ok"].(bool); has {
			ok = ok && b
		}
	}
	level := "notice"
	if action == "suspend" || !ok {
		level = "warn"
	}
	a.recordAudit("operation", level, "DAE 执行操作: "+action, map[string]string{
		"action": action, "client": requestClientIP(r),
	})
	if action != "validate" {
		(opsBridge{a}).refreshMihomoMeta(true)
		a.publishTelemetryOnce()
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if ok {
		w.WriteHeader(http.StatusOK)
	} else {
		w.WriteHeader(http.StatusBadGateway)
	}
	_, _ = w.Write(raw)
}
