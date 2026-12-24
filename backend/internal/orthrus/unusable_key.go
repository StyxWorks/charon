package orthrus

import (
	"crypto/rand"
	"fmt"
	"io"

	"golang.org/x/crypto/bcrypt"
)

// unusableKeyRandom supplies the random value hashed by UnusableAuthKeyHash. It is a variable so a test can make the read
// fail; production code leaves it as the system's secure random source.
var unusableKeyRandom io.Reader = rand.Reader

// unusableKeyCost is the bcrypt cost of the unusable key. It equals BcryptCost; a test can set it outside bcrypt's range.
var unusableKeyCost = BcryptCost

// UnusableAuthKeyHash returns a bcrypt hash of a random value that nobody holds. Storing it in place of an agent's key
// leaves the agent with no key that authenticates, and an admin can rotate a new key to use the agent again.
func UnusableAuthKeyHash() (string, error) {
	random := make([]byte, 32)
	if _, err := io.ReadFull(unusableKeyRandom, random); err != nil {
		return "", fmt.Errorf("orthrus: generate unusable key: %w", err)
	}
	hash, err := bcrypt.GenerateFromPassword(random, unusableKeyCost)
	if err != nil {
		return "", fmt.Errorf("orthrus: hash unusable key: %w", err)
	}
	return string(hash), nil
}
