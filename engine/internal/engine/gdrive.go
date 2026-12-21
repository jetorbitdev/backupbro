package engine

import (
	"context"
	"errors"

	"backupbro/engine/internal/gdrive"
)

// GDriveStartInput is POST /v1/gdrive/auth/start. Both fields are optional:
// empty means rclone's own OAuth client.
type GDriveStartInput struct {
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
}

// GDriveFinishInput is POST /v1/gdrive/auth/finish. RedirectURL is what the
// user pasted: the full redirect address, its query string, or the bare code.
type GDriveFinishInput struct {
	SessionID   string `json:"sessionId"`
	RedirectURL string `json:"redirectUrl"`
}

// GDriveAuthStart is POST /v1/gdrive/auth/start.
func (e *Engine) GDriveAuthStart(ctx context.Context, in GDriveStartInput) (gdrive.Session, error) {
	s, err := e.gauth.Start(ctx, in.ClientID, in.ClientSecret)
	if err != nil {
		return gdrive.Session{}, errf(503, "gdrive_auth_unavailable", "Login Google tidak bisa dimulai: %v", err)
	}
	return s, nil
}

// GDriveAuthFinish is POST /v1/gdrive/auth/finish. The token is returned to
// the panel, which sends it back as secrets.token when saving the
// destination; the engine never logs it.
func (e *Engine) GDriveAuthFinish(ctx context.Context, in GDriveFinishInput) (map[string]string, error) {
	tok, err := e.gauth.Finish(ctx, in.SessionID, in.RedirectURL)
	if err != nil {
		var ae *gdrive.AuthError
		switch {
		case errors.Is(err, gdrive.ErrSessionUnknown):
			return nil, errf(404, "gdrive_session_expired", "%v", err)
		case errors.Is(err, gdrive.ErrSessionExpired):
			return nil, errf(410, "gdrive_session_expired", "%v", err)
		case errors.As(err, &ae):
			return nil, errf(400, "gdrive_auth_failed", "%s", ae.Reason)
		}
		return nil, errf(502, "gdrive_auth_failed", "Login Google gagal: %v", err)
	}
	return map[string]string{"token": tok}, nil
}
