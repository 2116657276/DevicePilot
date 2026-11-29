package platform

import (
	"crypto/rand"
	"time"

	"github.com/google/uuid"
)

type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now().UTC() }

type RandomIDs struct{}

func (RandomIDs) New() uuid.UUID {
	value, err := uuid.NewRandomFromReader(rand.Reader)
	if err != nil {
		panic("unable to generate id: " + err.Error())
	}
	return value
}
