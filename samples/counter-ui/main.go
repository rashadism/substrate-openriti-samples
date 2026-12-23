// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

// counter-ui is a web page for trying out sessions of the counter agent.
package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const sessionsPath = "/_ate/v1alpha1/sessions"

//go:embed index.html
var page []byte

var (
	agentURL  = strings.TrimRight(os.Getenv("COUNTER_URL"), "/")
	tokenFile = os.Getenv("ATE_TOKEN_FILE")
	client    = &http.Client{
		Timeout:       60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	sessionID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	counts    = regexp.MustCompile(`memory count: (-?\d+) \| preserved file counter: (-?\d+) \| preserved rootfs counter: (-?\d+)`)
)

func main() {
	if agentURL == "" || tokenFile == "" {
		log.Fatal("COUNTER_URL and ATE_TOKEN_FILE must be set")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /api/sessions", func(w http.ResponseWriter, _ *http.Request) {
		id := make([]byte, 16)
		_, _ = rand.Read(id)
		manage(w, http.MethodPost, sessionsPath, `{"requestId":"`+hex.EncodeToString(id)+`"}`)
	})
	mux.HandleFunc("GET /api/sessions/{id}", withSession(func(w http.ResponseWriter, id string) {
		manage(w, http.MethodGet, sessionsPath+"/"+id, "")
	}))
	mux.HandleFunc("DELETE /api/sessions/{id}", withSession(func(w http.ResponseWriter, id string) {
		manage(w, http.MethodDelete, sessionsPath+"/"+id, "")
	}))
	mux.HandleFunc("POST /api/sessions/{id}/suspend", withSession(func(w http.ResponseWriter, id string) {
		manage(w, http.MethodPost, sessionsPath+"/"+id+"/suspend", "")
	}))
	mux.HandleFunc("POST /api/sessions/{id}/wake", withSession(func(w http.ResponseWriter, id string) {
		manage(w, http.MethodPost, sessionsPath+"/"+id+"/wake", "")
	}))
	mux.HandleFunc("POST /api/sessions/{id}/count", withSession(count))

	server := &http.Server{
		Addr:              ":8080",
		Handler:           sameSite(mux),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      75 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("counter-ui listening on %s, agent at %s", server.Addr, agentURL)
	log.Fatal(server.ListenAndServe())
}

// The page has no sign-in, so other sites must not be able to drive it from a visitor's browser.
func sameSite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site := r.Header.Get("Sec-Fetch-Site")
		if strings.HasPrefix(r.URL.Path, "/api/") && site != "" && site != "same-origin" && site != "none" {
			fail(w, http.StatusForbidden, "Cross-site requests are not allowed.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func withSession(next func(http.ResponseWriter, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !sessionID.MatchString(id) {
			fail(w, http.StatusBadRequest, "That is not a session id.")
			return
		}
		next(w, id)
	}
}

// Every call to the agent carries the component's token. Kubernetes renews the file, so it is read each time.
func agentRequest(method, path, body string) (*http.Request, error) {
	token, err := os.ReadFile(tokenFile)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(method, agentURL+path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	return req, nil
}

func manage(w http.ResponseWriter, method, path, body string) {
	req, err := agentRequest(method, path, body)
	if err != nil {
		fail(w, http.StatusInternalServerError, "The request to the agent could not be built.")
		return
	}
	relay(w, req)
}

func count(w http.ResponseWriter, id string) {
	req, err := agentRequest(http.MethodGet, "/", "")
	if err != nil {
		fail(w, http.StatusInternalServerError, "The request to the agent could not be built.")
		return
	}
	req.Header.Set("X-Session-Id", id)
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		fail(w, http.StatusBadGateway, "The agent could not be reached.")
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	took := time.Since(started).Milliseconds()
	m := counts.FindSubmatch(body)
	if resp.StatusCode != http.StatusOK || m == nil {
		status := resp.StatusCode
		if status == http.StatusOK {
			status = http.StatusBadGateway
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if json.Valid(body) {
			_, _ = w.Write(body)
			return
		}
		_ = json.NewEncoder(w).Encode(errorBody(strings.TrimSpace(string(body))))
		return
	}
	n := func(b []byte) int { v, _ := strconv.Atoi(string(b)); return v }
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"memory": n(m[1]), "file": n(m[2]), "rootfs": n(m[3]), "tookMs": took,
	})
}

func relay(w http.ResponseWriter, req *http.Request) {
	resp, err := client.Do(req)
	if err != nil {
		fail(w, http.StatusBadGateway, "The agent could not be reached.")
		return
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		w.Header().Set("Retry-After", ra)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, 64<<10))
}

func errorBody(message string) map[string]any {
	return map[string]any{"error": map[string]string{"message": message}}
}

func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorBody(message))
}
