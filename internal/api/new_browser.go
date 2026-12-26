package api

import (
	"context"
	"strings"
	"time"

	"bulwarkcp/internal/jobs"
	"bulwarkcp/internal/store/db"
)

// tellNewBrowser raises an alert when somebody signs in with a browser that has no cookie of an earlier sign-in to this account. A failure
// never keeps anybody out.
func (s *Server) tellNewBrowser(ctx context.Context, user db.User) {
	req := from(ctx)
	if _, owner, known := s.Auth.KnownDevice(ctx, req.client); known && owner == user.ID {
		return
	}
	ctx = context.WithoutCancel(ctx)
	setting, err := s.Store.Setting(ctx, jobs.SettingSignInAlerts)
	if err == nil && setting == "0" {
		return
	}
	if err == nil {
		place := "from " + req.client.IP
		if !req.proxied {
			place = "through an SSH tunnel"
		}
		err = jobs.TellNewBrowser(ctx, s.alerts(), user, jobs.BrowserSignIn{At: time.Now().Unix(), Browser: browserName(req.client.UserAgent), Place: place, Source: req.source()})
	}
	if err != nil {
		s.Log.Error("alert about an unknown browser", "user", user.ID, "error", err)
	}
}

// Browsers name others for compatibility, so the order counts.
var (
	browserMarks = [][2]string{
		{"Edg", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser/", "Samsung Internet"}, {"Vivaldi/", "Vivaldi"}, {"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"},
		{"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	}
	systemMarks = [][2]string{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"}, {"CrOS", "ChromeOS"}, {"Mac OS X", "macOS"}, {"Linux", "Linux"},
	}
)

// browserName is rough on purpose and made of our own words only: the header can hold anything.
func browserName(userAgent string) string {
	return firstMark(userAgent, browserMarks, "An unknown browser") + " on " + firstMark(userAgent, systemMarks, "an unknown system")
}

func firstMark(text string, marks [][2]string, unknown string) string {
	for _, m := range marks {
		if strings.Contains(text, m[0]) {
			return m[1]
		}
	}
	return unknown
}
