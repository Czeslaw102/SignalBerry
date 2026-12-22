package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The two application processes share the graphical client's QSettings file.
func uiSetting(dataDir, key string) string {
	data, _ := os.ReadFile(filepath.Join(filepath.Dir(dataDir), "signalberry-settings.ini"))
	general := true
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			general = line == "[General]"
			continue
		}
		if name, value, ok := strings.Cut(line, "="); general && ok && strings.TrimSpace(name) == key {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

const preferencesSchema = `
CREATE TABLE IF NOT EXISTS app_preferences (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	preview INTEGER NOT NULL DEFAULT 1,
	alerts INTEGER NOT NULL DEFAULT 1,
	auto_photo INTEGER NOT NULL DEFAULT 1,
	photo_on_mobile INTEGER NOT NULL DEFAULT 1,
	cache_mib INTEGER NOT NULL DEFAULT 64
);
INSERT OR IGNORE INTO app_preferences(id) VALUES (1);
`

type preferences struct {
	Preview       bool `json:"preview"`
	Alerts        bool `json:"alerts"`
	AutoPhoto     bool `json:"autoPhoto"`
	PhotoOnMobile bool `json:"photoOnMobile"`
	CacheMiB      int  `json:"cacheMiB"`
}

var defaultPreferences = preferences{Preview: true, Alerts: true, AutoPhoto: true, PhotoOnMobile: true, CacheMiB: 64}

func (a *account) loadPreferences(ctx context.Context) error {
	_, err := a.db.ExecContext(ctx, preferencesSchema)
	if err != nil {
		return err
	}
	p := &a.prefs
	err = a.db.QueryRowContext(ctx, "SELECT preview, alerts, auto_photo, photo_on_mobile, cache_mib FROM app_preferences WHERE id=1").
		Scan(&p.Preview, &p.Alerts, &p.AutoPhoto, &p.PhotoOnMobile, &p.CacheMiB)
	return err
}

func (a *account) preferences() preferences {
	a.prefsMu.Lock()
	defer a.prefsMu.Unlock()
	if a.prefs.CacheMiB == 0 {
		return defaultPreferences
	}
	return a.prefs
}

func (a *account) setPreference(ctx context.Context, key string, value int) (preferences, error) {
	a.prefsMu.Lock()
	defer a.prefsMu.Unlock()
	next := a.prefs
	switch key {
	case "preview", "alerts", "autoPhoto", "photoOnMobile":
		if value != 0 && value != 1 {
			return next, errors.New("Nieprawidłowa wartość ustawienia.")
		}
		switch key {
		case "preview":
			next.Preview = value == 1
		case "alerts":
			next.Alerts = value == 1
		case "autoPhoto":
			next.AutoPhoto = value == 1
		case "photoOnMobile":
			next.PhotoOnMobile = value == 1

		}
	case "cacheMiB":
		switch value {
		case 64, 128, 256, 512:
			next.CacheMiB = value
		default:
			return next, errors.New("Nieprawidłowy limit pamięci podręcznej.")
		}
	default:
		return next, errors.New("Nieznane ustawienie.")
	}
	if _, err := a.db.ExecContext(ctx, `UPDATE app_preferences SET preview=?, alerts=?, auto_photo=?, photo_on_mobile=?,
		cache_mib=? WHERE id=1`,
		next.Preview, next.Alerts, next.AutoPhoto, next.PhotoOnMobile, next.CacheMiB); err != nil {
		return a.prefs, err
	}
	a.prefs = next
	return next, nil
}

func (p preferences) notification(n notification, lang language) notification {
	if !p.Preview {
		n.body = lang.text("Nowa wiadomość")
	}
	return n
}
