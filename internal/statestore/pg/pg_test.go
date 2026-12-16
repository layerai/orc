package pg_test

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/layerai/orc/internal/state"
	"github.com/layerai/orc/internal/statestore/pg"
	"github.com/layerai/orc/internal/statestore/storetest"
)

// EnvTestDatabase names a database the tests may create schemas in. CI sets
// it; without it the tests skip.
const EnvTestDatabase = "ORC_TEST_POSTGRES"

var schemas atomic.Int64

func database(t *testing.T) {
	t.Helper()

	conn := os.Getenv(EnvTestDatabase)
	if conn == "" {
		t.Skipf("set %s to a Postgres connection string to test the pg store", EnvTestDatabase)
	}
	t.Setenv(pg.EnvConnString, conn)
}

func open(t *testing.T, c pg.Config) *pg.Store {
	t.Helper()

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	s, err := pg.Open(t.Context(), &c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	return s
}

func TestPostgresStore(t *testing.T) {
	database(t)

	storetest.Run(t, func(t *testing.T) (state.Store, func() state.Store) {
		c := pg.Config{Schema: fmt.Sprintf("orc_test_%d_%d", os.Getpid(), schemas.Add(1)), Key: "frostfall"}
		another := func() state.Store { return open(t, c) }
		return another(), another
	})
}

func TestPostgresStoreKeepsProjectsApart(t *testing.T) {
	database(t)
	schema := fmt.Sprintf("orc_test_%d_%d", os.Getpid(), schemas.Add(1))

	a := open(t, pg.Config{Schema: schema, Key: "a"})
	b := open(t, pg.Config{Schema: schema, Key: "b"})

	if _, err := a.Write(t.Context(), []byte("a"), ""); err != nil {
		t.Fatal(err)
	}
	if data, version, err := b.Read(t.Context()); err != nil || data != nil || version != "" {
		t.Fatalf("b sees %q at %q (%v)", data, version, err)
	}
}

func TestPostgresSettingsKeepPasswordsOut(t *testing.T) {
	for _, conn := range []string{
		"postgres://orc:secret@db/orc",
		"postgresql://orc@db/orc?password=secret",
		"host=db user=orc password=secret",
	} {
		err := (&pg.Config{Key: "k", ConnString: conn}).Validate()
		if err == nil || !strings.Contains(err.Error(), "must not hold a password") {
			t.Errorf("%q: err = %v", conn, err)
		}
	}

	for _, conn := range []string{"", "postgres://orc@db/orc?sslmode=require", "host=db user=orc"} {
		if err := (&pg.Config{Key: "k", ConnString: conn}).Validate(); err != nil {
			t.Errorf("%q: %v", conn, err)
		}
	}
}

// Builders that start together on a new database all create the schema and
// table; none of them may fail for it.
func TestPostgresStoreCreatesItsTableOnceUnderRacingBuilders(t *testing.T) {
	database(t)
	c := pg.Config{Schema: fmt.Sprintf("orc_test_%d_%d", os.Getpid(), schemas.Add(1)), Key: "frostfall"}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Go(func() {
			s, err := pg.Open(t.Context(), &c)
			if err != nil {
				errs <- err
				return
			}
			s.Close()
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Error(err)
	}
}
