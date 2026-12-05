package site

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/settings"
	"github.com/accnet/woodev/internal/store"
)

func TestValidationSlugsDomainsAndKinds(t *testing.T) {
	validSlugs := []string{"ab", "my-shop", "woo-2026-test", "a1"}
	for _, s := range validSlugs {
		if err := ValidateSlug(s); err != nil {
			t.Errorf("ValidateSlug(%q) unexpected err: %v", s, err)
		}
	}

	invalidSlugs := []string{"", "a", "-shop", "shop-", "MyShop", "my_shop", "localhost", "nginx", "mariadb", "woodev", "api", "a123456789012345678901234567890123456789012"}
	for _, s := range invalidSlugs {
		if err := ValidateSlug(s); !errors.Is(err, core.ErrValidation) {
			t.Errorf("ValidateSlug(%q) err = %v, want ErrValidation", s, err)
		}
	}

	if err := ValidateDomain("my-shop.localhost"); err != nil {
		t.Errorf("my-shop.localhost should be valid: %v", err)
	}
	if err := ValidateDomain("my-shop.test"); err != nil {
		t.Errorf("my-shop.test should be valid: %v", err)
	}
	for _, bad := range []string{"localhost", ".localhost", "my-shop.com", "a.b.localhost", "nginx.localhost"} {
		if err := ValidateDomain(bad); !errors.Is(err, core.ErrValidation) {
			t.Errorf("ValidateDomain(%q) err = %v, want ErrValidation", bad, err)
		}
	}

	if got := Slugify("My Awesome Woo Shop!!"); got != "my-awesome-woo-shop" {
		t.Errorf("Slugify = %q, want my-awesome-woo-shop", got)
	}
}

func TestConcurrentAllocationsUniqueAndConflictSafe(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	paths := core.Paths{Root: ws}
	st, err := store.Open(ctx, paths.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	if _, err := settings.InitWorkspace(ctx, st, settings.InitOptions{WorkspacePath: ws}); err != nil {
		t.Fatal(err)
	}

	repo := NewRepository(st)

	// 1. 20 concurrent distinct site allocations -> 20 unique UIDs, RedisDBs, DBNames, DBUsers, passwords
	const n = 20
	var wg sync.WaitGroup
	sites := make([]*Site, n)
	errs := make([]error, n)

	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			s, sec, err := repo.AllocateAndInsert(ctx, CreateRequest{
				Name: fmt.Sprintf("Shop %02d", idx),
				Slug: fmt.Sprintf("shop-%02d", idx),
				Kind: KindWooCommerce,
			}, ".localhost", "php-8.3")
			if err == nil && len(sec[SecretDBPassword]) != 32 {
				err = fmt.Errorf("expected 32-char db password, got len=%d", len(sec[SecretDBPassword]))
			}
			sites[idx] = s
			errs[idx] = err
		}(i)
	}
	wg.Wait()

	uids := make(map[int]bool)
	redisDBs := make(map[int]bool)
	dbNames := make(map[string]bool)
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("site %d allocation failed: %v", i, errs[i])
		}
		s := sites[i]
		if uids[s.UID] {
			t.Errorf("duplicate UID allocated: %d", s.UID)
		}
		uids[s.UID] = true
		if redisDBs[s.RedisDB] {
			t.Errorf("duplicate RedisDB allocated: %d", s.RedisDB)
		}
		redisDBs[s.RedisDB] = true
		if dbNames[s.DBName] {
			t.Errorf("duplicate DBName allocated: %s", s.DBName)
		}
		dbNames[s.DBName] = true
	}

	// 2. Concurrent duplicate slug -> exactly 1 succeeds, rest get ErrConflict
	var dupSuccess, dupConflict int
	var mu sync.Mutex
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := repo.AllocateAndInsert(ctx, CreateRequest{
				Name: "Race Shop",
				Slug: "race-shop",
			}, ".localhost", "php-8.3")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				dupSuccess++
			} else if errors.Is(err, core.ErrConflict) {
				dupConflict++
			} else {
				t.Errorf("unexpected error on duplicate slug race: %v", err)
			}
		}()
	}
	wg.Wait()
	if dupSuccess != 1 || dupConflict != 4 {
		t.Fatalf("duplicate slug race: success=%d conflict=%d, want 1 and 4", dupSuccess, dupConflict)
	}

	// 3. Release frees UID/RedisDB for reuse
	if err := repo.ReleaseAndDelete(ctx, sites[0].ID); err != nil {
		t.Fatalf("ReleaseAndDelete: %v", err)
	}
	reused, _, err := repo.AllocateAndInsert(ctx, CreateRequest{Name: "Reuse Shop", Slug: "reuse-shop"}, ".localhost", "php-8.3")
	if err != nil {
		t.Fatalf("re-allocate after release: %v", err)
	}
	if reused.UID != sites[0].UID || reused.RedisDB != sites[0].RedisDB {
		t.Errorf("expected freed UID %d / RedisDB %d reused, got %d / %d", sites[0].UID, sites[0].RedisDB, reused.UID, reused.RedisDB)
	}
}
