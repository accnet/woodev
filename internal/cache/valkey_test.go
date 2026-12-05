package cache

import (
	"strings"
	"testing"
)

func TestRenderACLFileDeterministicAndScoped(t *testing.T) {
	admin := "AdminSecretPassword12345678"
	out, err := RenderACLFile(admin, []SiteACLEntry{
		{Slug: "beta-shop", RedisDB: 2, Password: "BetaSitePassword1234567890"},
		{Slug: "alpha-wp", RedisDB: 1, Password: "AlphaSitePassword123456789"},
	})
	if err != nil {
		t.Fatalf("RenderACLFile: %v", err)
	}
	txt := string(out)
	for _, want := range []string{
		"user default on nopass -@all +ping",
		"user woodev_admin on >" + admin + " ~* &* +@all",
		"user site_alpha_wp on >AlphaSitePassword123456789 ~alpha-wp:* +@all -@dangerous +flushdb +info +client|setname -flushall",
		"user site_beta_shop on >BetaSitePassword1234567890 ~beta-shop:* +@all -@dangerous +flushdb +info +client|setname -flushall",
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("RenderACLFile missing %q:\n%s", want, txt)
		}
	}
	// Verify deterministic sorted order (alpha before beta).
	if strings.Index(txt, "site_alpha_wp") > strings.Index(txt, "site_beta_shop") {
		t.Errorf("expected deterministic alphabetical ACL ordering")
	}
}
