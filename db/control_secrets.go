package db

import "errors"

var colControlKey = secretColumn{"c2_listeners", "encryption_key", false, ""}
var colControlToken = secretColumn{"c2_listeners", "implant_token", false, ""}

func controlSecretColumn(kind string) (secretColumn, error) {
	switch kind {
	case "listener_key":
		return colControlKey, nil
	case "listener_token":
		return colControlToken, nil
	}
	return secretColumn{}, errors.New("unknown control secret kind")
}
func (d *DB) SealControlSecret(kind, value string) (string, error) {
	col, err := controlSecretColumn(kind)
	if err != nil {
		return "", err
	}
	return sealSecret(col, value)
}
func (d *DB) OpenControlSecret(kind, value string) (string, error) {
	col, err := controlSecretColumn(kind)
	if err != nil {
		return "", err
	}
	return openSecret(col, value)
}
