// Package auth provides single-user password auth with Postgres-backed sessions.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"regexp"

	"golang.org/x/crypto/argon2"
)

const (
	argon2Time    = 3
	argon2Memory  = 64 * 1024 // 64 MB
	argon2Threads = 4
	argon2KeyLen  = 32
	saltLength    = 16
)

var (
	ErrInvalidPasswordHash = errors.New("invalid password hash format")
	ErrInvalidPassword     = errors.New("invalid password")
)

type passwordHash struct {
	hash    []byte
	salt    []byte
	time    uint32
	memory  uint32
	threads uint8
}

// HashPassword returns an encoded Argon2id hash of the password.
func HashPassword(password string) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	h := argon2.IDKey([]byte(password), salt, argon2Time, argon2Memory, argon2Threads, argon2KeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%x$%x",
		argon2Memory, argon2Time, argon2Threads, salt, h), nil
}

// VerifyPassword checks password against an encoded hash in constant time.
func VerifyPassword(password, encoded string) error {
	info, err := parsePasswordHash(encoded)
	if err != nil {
		return err
	}
	computed := argon2.IDKey([]byte(password), info.salt, info.time, info.memory, info.threads, uint32(len(info.hash)))
	if subtle.ConstantTimeCompare(info.hash, computed) == 1 {
		return nil
	}
	return ErrInvalidPassword
}

var hashRe = regexp.MustCompile(`^\$argon2id\$v=19\$m=(\d+),t=(\d+),p=(\d+)\$([a-f0-9]+)\$([a-f0-9]+)$`)

func parsePasswordHash(encoded string) (*passwordHash, error) {
	m := hashRe.FindStringSubmatch(encoded)
	if len(m) != 6 {
		return nil, ErrInvalidPasswordHash
	}
	var memory, t, threads uint32
	if _, err := fmt.Sscanf(m[1], "%d", &memory); err != nil {
		return nil, ErrInvalidPasswordHash
	}
	if _, err := fmt.Sscanf(m[2], "%d", &t); err != nil {
		return nil, ErrInvalidPasswordHash
	}
	if _, err := fmt.Sscanf(m[3], "%d", &threads); err != nil {
		return nil, ErrInvalidPasswordHash
	}
	salt := make([]byte, len(m[4])/2)
	if _, err := fmt.Sscanf(m[4], "%x", &salt); err != nil {
		return nil, ErrInvalidPasswordHash
	}
	hash := make([]byte, len(m[5])/2)
	if _, err := fmt.Sscanf(m[5], "%x", &hash); err != nil {
		return nil, ErrInvalidPasswordHash
	}
	return &passwordHash{hash: hash, salt: salt, time: t, memory: memory, threads: uint8(threads)}, nil
}
