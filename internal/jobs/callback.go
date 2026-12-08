package jobs

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

type callbackPayload struct {
	JobID        string          `json:"job_id"`
	CallbackID   string          `json:"callback_id,omitempty"`
	Status       string          `json:"status"`
	Outputs      []domain.Output `json:"outputs,omitempty"`
	Probe        *callbackProbe  `json:"probe,omitempty"`
	LoudnessLUFS *float64        `json:"loudness_lufs,omitempty"`
	ErrorCode    string          `json:"error_code,omitempty"`
	ErrorMessage string          `json:"error_message,omitempty"`
}

type callbackProbe struct {
	DurationMS int64          `json:"duration_ms"`
	Audio      *callbackAudio `json:"audio,omitempty"`
}

type callbackAudio struct {
	Codec      string `json:"codec"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
	BitRate    int64  `json:"bit_rate"`
}

func callbackProbeFrom(p *domain.ProbeResult) *callbackProbe {
	if p == nil {
		return nil
	}
	cp := &callbackProbe{DurationMS: p.DurationMillis()}
	if p.Audio != nil {
		cp.Audio = &callbackAudio{
			Codec: p.Audio.Codec, SampleRate: p.Audio.SampleRate,
			Channels: p.Audio.Channels, BitRate: p.Audio.BitRate,
		}
	}
	return cp
}

func (r *runner) notifyCallback(job *domain.Job, status string, outputs []domain.Output, errCode, errMsg string) {
	r.notifyCallbackMeta(job, status, outputs, nil, nil, "", "")
}

func (r *runner) notifyCallbackMeta(job *domain.Job, status string, outputs []domain.Output, probe *domain.ProbeResult, loudness *float64, errCode, errMsg string) {
	if job == nil || strings.TrimSpace(job.CallbackURL) == "" {
		return
	}
	u, err := url.Parse(job.CallbackURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		r.logger.Warn("callback_invalid_url", "job_id", job.ID)
		return
	}

	body, err := json.Marshal(callbackPayload{
		JobID:        job.ID,
		CallbackID:   job.CallbackID,
		Status:       status,
		Outputs:      outputs,
		Probe:        callbackProbeFrom(probe),
		LoudnessLUFS: loudness,
		ErrorCode:    errCode,
		ErrorMessage: errMsg,
	})
	if err != nil {
		r.logger.Warn("callback_marshal_failed", "job_id", job.ID, "error", err)
		return
	}

	client := newSafeCallbackClient(r.cfg, u.Hostname())
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, job.CallbackURL, bytes.NewReader(body))
		if err != nil {
			cancel()
			r.logger.Warn("callback_request_failed", "job_id", job.ID, "error", err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if r.cfg.CallbackSigningSecret != "" {
			ts := strconv.FormatInt(time.Now().Unix(), 10)
			mac := hmac.New(sha256.New, []byte(r.cfg.CallbackSigningSecret))
			mac.Write([]byte(ts))
			mac.Write([]byte("."))
			mac.Write(body)
			req.Header.Set("X-Timestamp", ts)
			req.Header.Set("X-Signature", hex.EncodeToString(mac.Sum(nil)))
		}

		resp, err := client.Do(req)
		cancel()
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				r.logger.Info("callback_delivered", "job_id", job.ID, "status", status)
				return
			}
			if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				r.logger.Warn("callback_rejected", "job_id", job.ID, "http_status", resp.StatusCode)
				return
			}
			err = fmt.Errorf("http %d", resp.StatusCode)
		}
		r.logger.Warn("callback_attempt_failed", "job_id", job.ID, "attempt", attempt+1, "error", err)
	}
}

func newSafeCallbackClient(cfg *config.Config, reqHost string) *http.Client {
	allowPrivate := isExplicitlyAllowlistedHost(reqHost, cfg.CallbackHostAllowlist)
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(network, address string, c syscall.RawConn) error {
			if allowPrivate {
				return nil
			}
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil {
				return errors.New("invalid remote IP")
			}
			if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
				return fmt.Errorf("callback destination IP %s is blocked", ip.String())
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: dialer.DialContext,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func isExplicitlyAllowlistedHost(host, allowlist string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	for _, entry := range strings.Split(allowlist, ",") {
		if strings.ToLower(strings.TrimSpace(entry)) == h && h != "" {
			return true
		}
	}
	return false
}
