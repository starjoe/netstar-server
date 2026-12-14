package activity

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStoredActivityCodes(t *testing.T) {
	expected := map[Activity]string{
		150:   "exit.node.create",
		151:   "exit.node.update",
		152:   "exit.node.delete",
		90001: "user.password.reset",
		90002: "user.local.profile.update",
		90003: "user.local.mfa.reset",
		90004: "user.local.sessions.revoke",
		90005: "user.local.recovery.sent",
		90006: "user.local.password.recovered",
		99999: "account.delete",
	}
	for stored, code := range expected {
		assert.Equal(t, code, stored.StringCode(), "stored activity %d", stored)
	}
}
