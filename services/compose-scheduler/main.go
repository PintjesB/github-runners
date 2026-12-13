// compose-scheduler dispatches the existing GitHub workflows from dedicated sidecars.
// It never merges pull requests or deploys containers itself.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"strconv"
	"time"
	_ "time/tzdata"
)

const (
	repository = "PintjesB/docker-compose"
	workflow = "nightly-renovate-merge.yml"
	recovery = "komodo-deploy.yml"
	branch = "master"
	healthPath = "/tmp/compose-scheduler-heartbeat"
	tokenPath = "/run/secrets/github_dispatch_token"
	pollInterval = 5 * time.Second
)

var brussels = mustLocation("Europe/Brussels")

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil { panic(err) }
	return loc
}

type config struct {
	role string
	tokenFile string
	apiURL string
	smokeAt time.Time
	startMinute int
}

// parseStartTime accepts an unambiguous Brussels-local HH:MM start time.
func parseStartTime(raw string) (int, error) {
	if raw == "" { raw = "03:00" }
	if len(raw) != 5 || raw[2] != ':' {
		return 0, fmt.Errorf("SCHEDULER_START_TIME must be HH:MM, got %q", raw)
	}
	for _, index := range []int{0, 1, 3, 4} {
		if raw[index] < '0' || raw[index] > '9' {
			return 0, fmt.Errorf("SCHEDULER_START_TIME must use decimal digits, got %q", raw)
		}
	}
	hour, hourErr := strconv.Atoi(raw[:2])
	minute, minuteErr := strconv.Atoi(raw[3:])
	if hourErr != nil || minuteErr != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, fmt.Errorf("SCHEDULER_START_TIME must be a valid 24-hour HH:MM, got %q", raw)
	}
	return hour*60 + minute, nil
}

func startTimeText(startMinute int) string {
	return fmt.Sprintf("%02d:%02d", startMinute/60, startMinute%60)
}

func readConfig() (config, error) {
	role := strings.ToLower(os.Getenv("SCHEDULER_ROLE"))
	if role != "primary" && role != "standby" {
		return config{}, errors.New("SCHEDULER_ROLE must be primary or standby")
	}
	tokenFile := os.Getenv("GITHUB_TOKEN_FILE")
	if tokenFile == "" { tokenFile = tokenPath }
	secret, err := os.ReadFile(tokenFile)
	if err != nil { return config{}, fmt.Errorf("read GitHub token file: %w", err) }
	if strings.TrimSpace(string(secret)) == "" {
		return config{}, errors.New("GitHub token file is empty")
	}
	startMinute, err := parseStartTime(os.Getenv("SCHEDULER_START_TIME"))
	if err != nil { return config{}, err }
	var smokeAt time.Time
	if raw := os.Getenv("SCHEDULER_SMOKE_AT"); raw != "" {
		smokeAt, err = time.Parse(time.RFC3339, raw)
		if err != nil { return config{}, fmt.Errorf("invalid SCHEDULER_SMOKE_AT: %w", err) }
		// A smoke trigger is a one-time dry run, never a production merge.
	}
	return config{role: role, tokenFile: tokenFile, apiURL: "https://api.github.com", smokeAt: smokeAt, startMinute: startMinute}, nil
}

// windowMinute uses Brussels wall-clock minutes; the two-hour window may
// cross midnight. The nonexistent spring DST hour is never dispatched.
func windowMinute(now time.Time, startMinute int) (int, bool) {
	t := now.In(brussels)
	elapsed := (t.Hour()*60 + t.Minute() - startMinute + 1440) % 1440
	return elapsed, elapsed < 120
}

// Primary dispatches at start+2m05s and every five minutes thereafter;
// standby checks the same slot 70 seconds later. Never replay old slots.
func slot(now time.Time, role string, startMinute int) (time.Time, bool) {
	minute, inside := windowMinute(now, startMinute)
	if !inside { return time.Time{}, false }
	t := now.In(brussels)
	if role == "primary" && minute%5 == 2 && t.Second() >= 5 {
		return t.Truncate(time.Minute), true
	}
	if role == "standby" && minute%5 == 3 && t.Second() >= 15 {
		return t.Truncate(time.Minute).Add(-time.Minute), true
	}
	return time.Time{}, false
}

func slotID(t time.Time) string { return t.Format(time.RFC3339) }
func runTitle(t time.Time, target string) string {
	if target == recovery { return "Komodo recovery " + slotID(t) }
	return "compose-scheduler " + slotID(t)
}

// Offset from the configured start so recovery never shares a merge slot.
func recoverySlot(now time.Time, role string, startMinute int) (time.Time, bool) {
	minute, _ := windowMinute(now, startMinute)
	t := now.In(brussels).Truncate(time.Minute)
	if role == "primary" && minute%60 == 30 && now.Second() >= 5 {
		return t, true
	}
	if role == "standby" && minute%60 == 31 && now.Second() >= 15 {
		return t.Add(-time.Minute), true
	}
	return time.Time{}, false
}

type github struct {
	http *http.Client
	root string
	tokenFile string
}

func (g *github) request(ctx context.Context, method, path string, payload io.Reader) (*http.Response, error) {
	u, err := url.Parse(g.root + path)
	if err != nil { return nil, err }
	if u.Scheme != "https" && !(u.Scheme == "http" && strings.HasPrefix(u.Host, "127.0.0.1:")) {
		return nil, errors.New("GitHub API endpoint requires HTTPS")
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), payload)
	if err != nil { return nil, err }
	secret, err := os.ReadFile(g.tokenFile)
	if err != nil { return nil, fmt.Errorf("read GitHub token file: %w", err) }
	token := strings.TrimSpace(string(secret))
	if token == "" { return nil, errors.New("GitHub token file is empty") }
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "pintjesb-compose-scheduler")
	if payload != nil { req.Header.Set("Content-Type", "application/json") }
	return g.http.Do(req)
}

func endpoint(target string) string {
	return "/repos/" + repository + "/actions/workflows/" + target
}

// exists checks the exact slot title, not merely any recent workflow run.
// Restrict the query to the slot's creation interval, including clock skew.
// Never dispatch if the returned history is incomplete or malformed.
func (g *github) exists(ctx context.Context, t time.Time, target string) (bool, error) {
	query := url.Values{
		"event": {"workflow_dispatch"},
		"branch": {branch},
		"created": {">=" + t.Add(-5*time.Minute).UTC().Format(time.RFC3339)},
		"per_page": {"20"},
	}
	path := endpoint(target) + "/runs?" + query.Encode()
	resp, err := g.request(ctx, http.MethodGet, path, nil)
	if err != nil { return false, err }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("GitHub list workflow runs: HTTP %d", resp.StatusCode)
	}
	const maxResponse = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil { return false, fmt.Errorf("read workflow runs: %w", err) }
	if len(body) > maxResponse {
		return false, errors.New("workflow runs response exceeds safe size limit")
	}
	var data struct {
		TotalCount *int `json:"total_count"`
		Runs []struct {
			DisplayTitle string `json:"display_title"`
			Event string `json:"event"`
			HeadBranch string `json:"head_branch"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return false, fmt.Errorf("decode workflow runs: %w", err)
	}
	if data.TotalCount == nil || *data.TotalCount < len(data.Runs) || data.Runs == nil {
		return false, errors.New("invalid workflow runs response")
	}
	for _, run := range data.Runs {
		if run.DisplayTitle == "" || run.Event != "workflow_dispatch" || run.HeadBranch != branch {
			return false, errors.New("unexpected workflow run in filtered history")
		}
		if run.DisplayTitle == runTitle(t, target) {
			return true, nil
		}
	}
	if *data.TotalCount != len(data.Runs) || strings.Contains(resp.Header.Get("Link"), `rel="next"`) {
		return false, errors.New("incomplete slot history; refusing duplicate dispatch")
	}
	return false, nil
}

// Recovery can only request a fresh evaluation of master. The scheduler
// supplies no revision, gate ID, stack, deployment flags or Komodo credentials.
func (g *github) dispatch(ctx context.Context, t time.Time, startMinute int, target string) error {
	var inputs map[string]string
	switch target {
	case workflow:
		inputs = map[string]string{
			"dry_run": "false",
			"scheduler_dispatch": "true",
			"schedule_slot": slotID(t),
			"schedule_start_time": startTimeText(startMinute),
		}
	case recovery:
		inputs = map[string]string{"recovery_slot": slotID(t)}
	default:
		return errors.New("unknown workflow")
	}
	body, err := json.Marshal(map[string]any{"ref": branch, "inputs": inputs})
	if err != nil { return err }
	resp, err := g.request(ctx, http.MethodPost, endpoint(target)+"/dispatches", strings.NewReader(string(body)))
	if err != nil { return err }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("GitHub dispatch: HTTP %d", resp.StatusCode)
	}
	return nil
}

// dispatchSmoke is intentionally hardwired to dry_run=true and
// scheduler_dispatch=false. It cannot request a merge or window override.
func (g *github) dispatchSmoke(ctx context.Context, at time.Time) error {
	body, err := json.Marshal(map[string]any{
		"ref": branch,
		"inputs": map[string]string{
			"dry_run": "true",
			"scheduler_dispatch": "false",
			"schedule_slot": "smoke-" + at.Format(time.RFC3339),
		},
	})
	if err != nil { return err }
	resp, err := g.request(ctx, http.MethodPost, endpoint(workflow)+"/dispatches", strings.NewReader(string(body)))
	if err != nil { return err }
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("GitHub smoke dispatch: HTTP %d", resp.StatusCode)
	}
	return nil
}

func smokeDue(now, at time.Time, role string) bool {
	return role == "primary" && !at.IsZero() && !now.Before(at) && now.Before(at.Add(45*time.Second))
}

type scheduler struct {
	cfg config
	api *github
	log *slog.Logger
	lastSlot string
	lastSmoke string
	clock func() time.Time
}

func (s *scheduler) tick(ctx context.Context, now time.Time) {
	// Separate short-lived diagnostic trigger: one dry-run-only dispatch.
	// It never changes the normal overnight scheduling decisions.
	if smokeDue(now, s.cfg.smokeAt, s.cfg.role) {
		key := s.cfg.smokeAt.Format(time.RFC3339)
		if s.lastSmoke != key {
			s.lastSmoke = key
			smokeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			err := s.api.dispatchSmoke(smokeCtx, s.cfg.smokeAt)
			cancel()
			if err != nil {
				s.log.Error("smoke dispatch failed", "scheduled_at", key, "error", err)
			} else {
				s.log.Info("smoke dry-run workflow dispatched", "scheduled_at", key,
					"dispatched_at", time.Now().Format(time.RFC3339Nano),
					"role", s.cfg.role)
			}
		}
	}
	target := workflow
	t, ready := slot(now, s.cfg.role, s.cfg.startMinute)
	if !ready {
		target = recovery
		t, ready = recoverySlot(now, s.cfg.role, s.cfg.startMinute)
	}
	if !ready { return }
	id := slotID(t)
	if id == s.lastSlot { return }
	// Do not retry ambiguous POSTs in the same slot.
	// A restart rechecks GitHub, and standby checks independently.
	s.lastSlot = id
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	found, err := s.api.exists(ctx, t, target)
	if err != nil {
		s.log.Error("cannot verify slot; fail closed", "slot", id, "role", s.cfg.role, "error", err)
		return
	}
	if found {
		s.log.Info("slot already dispatched", "slot", id, "role", s.cfg.role)
		return
	}
	clock := time.Now
	if s.clock != nil { clock = s.clock }
	if _, inside := windowMinute(clock(), s.cfg.startMinute); target == workflow && !inside {
		s.log.Warn("dispatch skipped outside merge window", "slot", id)
		return
	}
	if err := s.api.dispatch(ctx, t, s.cfg.startMinute, target); err != nil {
		s.log.Error("dispatch failed", "slot", id, "role", s.cfg.role, "error", err)
		return
	}
	s.log.Info("workflow dispatched", "workflow", target, "slot", id, "role", s.cfg.role)
}

func writeHeartbeat() error {
	return os.WriteFile(healthPath, []byte("alive\n"), 0600)
}

func healthy() bool {
	st, err := os.Stat(healthPath)
	return err == nil && time.Since(st.ModTime()) >= 0 && time.Since(st.ModTime()) < 40*time.Second
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--healthcheck" {
		if !healthy() { os.Exit(1) }
		return
	}
	probe := len(os.Args) == 2 && os.Args[1] == "--probe"
	if !probe && len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: scheduler [--healthcheck|--probe]")
		os.Exit(2)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := readConfig()
	if err != nil {
		logger.Error("invalid scheduler configuration", "error", err)
		os.Exit(1)
	}
	logger.Info("scheduler started", "role", cfg.role, "timezone", "Europe/Brussels", "start_time", startTimeText(cfg.startMinute), "window_minutes", 120, "repository", repository)
	if !cfg.smokeAt.IsZero() {
		logger.Info("one-shot dry-run diagnostic configured", "at", cfg.smokeAt.Format(time.RFC3339), "role", cfg.role)
	}
	client := &http.Client{Timeout: 20*time.Second}
	s := &scheduler{cfg: cfg, api: &github{http: client, root: cfg.apiURL, tokenFile: cfg.tokenFile}, log: logger}
	if probe {
		// Read-only credential check; safe to run at any hour, no merges.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := s.api.exists(ctx, time.Now(), workflow); err != nil {
			logger.Error("GitHub API probe failed", "error", err)
			os.Exit(1)
		}
		logger.Info("GitHub API probe successful; no workflow dispatch sent")
		return
	}
	if err := writeHeartbeat(); err != nil {
		logger.Error("heartbeat write failed", "error", err)
		os.Exit(1)
	}
	// Keep liveness independent of API latency. An API timeout is not a
	// reason to restart and risk sending an ambiguous dispatch twice.
	go func() {
		heartbeat := time.NewTicker(10 * time.Second)
		defer heartbeat.Stop()
		for range heartbeat.C {
			if err := writeHeartbeat(); err != nil {
				logger.Error("heartbeat write failed", "error", err)
				os.Exit(1)
			}
		}
	}()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		s.tick(context.Background(), time.Now())
		<-ticker.C
	}
}
