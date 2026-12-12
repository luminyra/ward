package app

import "uuid"

// ParseID reads an app ID as clients send it. A malformed ID names no app,
// so it reports ErrNotFound.
func ParseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, ErrNotFound
	}
	return id, nil
}
