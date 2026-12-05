package enrich

import (
	"os"
	"testing"

	"github.com/hexsen929/openai/db"
)

func TestMain(m *testing.M) {
	db.SuffixTestDatabase("enrich")
	os.Exit(m.Run())
}
