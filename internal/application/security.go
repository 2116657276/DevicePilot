package application

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"

	"golang.org/x/crypto/bcrypt"
)

type BcryptPasswordHasher struct {
	Cost int
}

func (h BcryptPasswordHasher) Hash(password string) (string, error) {
	cost := h.Cost
	if cost == 0 {
		cost = bcrypt.DefaultCost
	}
	value, err := bcrypt.GenerateFromPassword([]byte(password), cost)
	return string(value), err
}

func (h BcryptPasswordHasher) Compare(encoded, password string) error {
	return bcrypt.CompareHashAndPassword([]byte(encoded), []byte(password))
}

type RandomTokenIssuer struct{}

func (RandomTokenIssuer) Issue() (string, []byte, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", nil, err
	}
	plain := base64.RawURLEncoding.EncodeToString(bytes)
	digest := sha256.Sum256([]byte(plain))
	return plain, digest[:], nil
}
