//go:build !windows

package engine

import "errors"

// Only Windows needs the runtime provided: the other systems have no decision to take.
func systemNeedsRuntime() bool { return false }

func verifyMicrosoftSignature(string) error {
	return errors.New("contrôle de signature disponible seulement sous Windows")
}
