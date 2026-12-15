package main

import "database/sql"

// encryptForStorage is sealForStore for a message row's body, for tests that
// store rows by hand.
func encryptForStorage(s *accountSession, plaintext string) (body sql.NullString, gen int64, stored func()) {
	ct, gen, stored := sealForStore(s.keys, plaintext)
	return sql.NullString{String: ct, Valid: true}, gen, stored
}
