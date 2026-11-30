package db

import "errors"

var colControlKey = secretColumn{"c2_listeners", "encryption_key", false, ""}
var colVPSKey = secretColumn{"vps_hosts", "ssh_key", false, ""}
var colVPSPassword = secretColumn{"vps_hosts", "ssh_password", false, ""}
var colVPSSocks = secretColumn{"vps_hosts", "socks_password", false, ""}
var colControlToken = secretColumn{"c2_listeners", "implant_token", false, ""}

func controlSecretColumn(kind string) (secretColumn, error) {
	switch kind {
	case "vps_key":
		return colVPSKey, nil
	case "vps_password":
		return colVPSPassword, nil
	case "vps_socks":
		return colVPSSocks, nil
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
