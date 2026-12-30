package main

import (
	"testing"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/models"
)

// The platform never reads a replaced strategy again, so its events must not be deleted
func TestRescannedKeepsReplacedStrategy(t *testing.T) {
	p := &models.Project{Addresses: models.Addresses{Token: "0xT", Strategy: "0xOLD"}}
	if got := rescanned(p)["strategy"]; got != "0xOLD" {
		t.Errorf("strategy = %s, want the deployed one", got)
	}
	p.Security = &models.SecurityState{Strategy: "0xNEW"}
	if got := rescanned(p)["strategy"]; got != "0xNEW" {
		t.Errorf("strategy = %s, want the current one", got)
	}
}
