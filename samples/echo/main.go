// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

// echo is an agent that calls postman-echo.com, and a web page that calls the agent.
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
	"os/signal"
	"strings"
	"syscall"
	"time"
)

//go:embed index.html
var page []byte

var client = &http.Client{Timeout: 30 * time.Second}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "agent" {
		agent()
		return
	}
	ui()
}

func agent() {
	// A suspend follows SIGTERM, and a process that has exited cannot be suspended.
	signal.Ignore(syscall.SIGTERM)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		held := os.Getenv("ECHO_TOKEN")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"held":       held,
			"received":   received(held),
			"undeclared": fetch("https://example.org/", ""),
		})
	})
	log.Fatal((&http.Server{Addr: ":80", Handler: mux, ReadHeaderTimeout: 10 * time.Second}).ListenAndServe())
}

func received(held string) string {
	body := fetch("https://postman-echo.com/headers", held)
	var echoed struct {
		Headers map[string]string `json:"headers"`
	}
	if json.Unmarshal([]byte(body), &echoed) != nil {
		return body
	}
	return echoed.Headers["authorization"]
}

func fetch(url, authorization string) string {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err.Error()
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return resp.Status
	}
	return string(body)
}

func ui() {
	agentURL := strings.TrimRight(os.Getenv("ECHO_URL"), "/")
	tokenFile := os.Getenv("ATE_TOKEN_FILE")
	if agentURL == "" || tokenFile == "" {
		log.Fatal("ECHO_URL and ATE_TOKEN_FILE must be set")
	}
	// Every call to the agent carries the component's token. Kubernetes renews the file, so it is read each time.
	call := func(method, path, session, body string) (*http.Response, error) {
		token, err := os.ReadFile(tokenFile)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequest(method, agentURL+path, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		if session != "" {
			req.Header.Set("X-Session-Id", session)
		}
		return client.Do(req)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	// One call is one session: started, called once and deleted.
	mux.HandleFunc("POST /api/call", func(w http.ResponseWriter, r *http.Request) {
		// The page has no sign-in, so other sites must not be able to drive it from a visitor's browser.
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			http.Error(w, "Cross-site requests are not allowed.", http.StatusForbidden)
			return
		}
		id := make([]byte, 16)
		_, _ = rand.Read(id)
		created, err := call(http.MethodPost, "/_ate/v1alpha1/sessions", "", `{"requestId":"`+hex.EncodeToString(id)+`"}`)
		if err != nil {
			http.Error(w, "The agent could not be reached.", http.StatusBadGateway)
			return
		}
		var session struct {
			ID string `json:"id"`
		}
		err = json.NewDecoder(io.LimitReader(created.Body, 64<<10)).Decode(&session)
		created.Body.Close()
		if err != nil || session.ID == "" {
			http.Error(w, "The agent did not start a session: "+created.Status, http.StatusBadGateway)
			return
		}
		defer func() {
			if deleted, err := call(http.MethodDelete, "/_ate/v1alpha1/sessions/"+session.ID, "", ""); err == nil {
				deleted.Body.Close()
			}
		}()
		resp, err := call(http.MethodGet, "/", session.ID, "")
		if err != nil {
			http.Error(w, "The agent could not be reached.", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 64<<10))
	})
	log.Fatal((&http.Server{Addr: ":8080", Handler: mux, ReadHeaderTimeout: 10 * time.Second}).ListenAndServe())
}
