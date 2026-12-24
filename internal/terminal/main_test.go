package terminal

import (
	"os"
	"testing"

	"github.com/loosilo/contextswitch/internal/testenv"
)

func TestMain(m *testing.M) { os.Exit(testenv.Run(m)) }
