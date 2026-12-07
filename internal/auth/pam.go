//go:build pam

package auth

import (
	"errors"

	"github.com/msteinert/pam/v2"
)

const pamAvailable = true

// pamAuthenticate verifies a password through PAM. For local accounts,
// pam_unix has to read /etc/shadow: virtdock needs root, or the shadow group
// where the distribution has one (see warnShadowUnreadable).
func pamAuthenticate(service, username, password string) error {
	t, err := pam.StartFunc(service, username, func(s pam.Style, msg string) (string, error) {
		switch s {
		case pam.PromptEchoOff, pam.PromptEchoOn:
			return password, nil
		case pam.ErrorMsg, pam.TextInfo:
			return "", nil
		}
		return "", errors.New("unsupported PAM conversation")
	})
	if err != nil {
		return err
	}
	defer t.End()
	if err := t.Authenticate(pam.DisallowNullAuthtok); err != nil {
		return err
	}
	return t.AcctMgmt(pam.Silent)
}
