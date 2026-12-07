//go:build !pam

package auth

import "errors"

const pamAvailable = false

func pamAuthenticate(_, _, _ string) error {
	return errors.New("built without PAM support")
}
