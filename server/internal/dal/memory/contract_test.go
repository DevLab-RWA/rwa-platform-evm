package memory

import (
	"testing"

	"github.com/devlab-rwa/rwa-platform-evm/server/internal/dal/repotest"
)

func TestRepositoryContract(t *testing.T) {
	repotest.Run(t, New())
}
