package site

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/accnet/woodev/internal/core"
)

var (
	slugRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
	nonSlugRe  = regexp.MustCompile(`[^a-z0-9-]+`)
	multiHypRe = regexp.MustCompile(`-{2,}`)
)

var reservedSlugs = map[string]bool{
	"localhost":  true,
	"woodev":     true,
	"nginx":      true,
	"mariadb":    true,
	"mysql":      true,
	"redis":      true,
	"valkey":     true,
	"mailpit":    true,
	"adminer":    true,
	"php":        true,
	"www":        true,
	"default":    true,
	"admin":      true,
	"root":       true,
	"api":        true,
	"assets":     true,
	"sites":      true,
	"services":   true,
	"runtimes":   true,
	"backups":    true,
	"settings":   true,
	"onboarding": true,
	"system":     true,
	"internal":   true,
	"new":        true,
}

// Slugify converts a human site name into a URL-safe lowercase slug candidate.
func Slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = multiHypRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 41 {
		s = strings.TrimRight(s[:41], "-")
	}
	return s
}

// ValidateSlug enforces SITE-01 slug rules (`^[a-z0-9][a-z0-9-]{1,40}$`, no trailing hyphen, non-reserved).
func ValidateSlug(slug string) error {
	if !slugRe.MatchString(slug) || strings.HasSuffix(slug, "-") {
		return core.ValidationError("slug",
			fmt.Sprintf("invalid site slug %q", slug),
			"Use 2–41 lowercase letters, digits, and hyphens (cannot start or end with a hyphen).",
			nil,
		)
	}
	if reservedSlugs[slug] {
		return core.ValidationError("slug",
			fmt.Sprintf("slug %q is reserved", slug),
			"Choose a different site slug.",
			nil,
		)
	}
	return nil
}

// ValidateDomainSuffix ensures suffix is ".localhost" or ".test" (ADR-009).
func ValidateDomainSuffix(suffix string) error {
	if suffix != ".localhost" && suffix != ".test" {
		return core.ValidationError("domain_suffix",
			fmt.Sprintf("unsupported domain suffix %q", suffix),
			"Use '.localhost' (zero-config default) or '.test'.",
			nil,
		)
	}
	return nil
}

// ValidateDomain validates a full local site hostname (never bare "localhost").
func ValidateDomain(domain string) error {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" || d == "localhost" || d == ".localhost" || d == ".test" || len(d) > 253 {
		return core.ValidationError("domain", fmt.Sprintf("invalid domain %q", domain), "Provide a hostname like 'my-shop.localhost'.", nil)
	}
	var label string
	switch {
	case strings.HasSuffix(d, ".localhost"):
		label = strings.TrimSuffix(d, ".localhost")
	case strings.HasSuffix(d, ".test"):
		label = strings.TrimSuffix(d, ".test")
	default:
		return core.ValidationError("domain", fmt.Sprintf("domain %q must end with .localhost or .test", domain), "Use .localhost or .test suffix.", nil)
	}
	if strings.Contains(label, ".") || ValidateSlug(label) != nil {
		return core.ValidationError("domain", fmt.Sprintf("invalid domain label %q", label), "Use a valid single-label site slug before .localhost or .test.", nil)
	}
	return nil
}

// ValidateKind checks site template kind ("wp", "woo", "blank").
func ValidateKind(k Kind) error {
	switch k {
	case KindWordPress, KindWooCommerce, KindBlank:
		return nil
	default:
		return core.ValidationError("kind", fmt.Sprintf("invalid site kind %q", k), "Choose 'wp', 'woo', or 'blank'.", nil)
	}
}

// NormalizeCreateRequest applies defaults and validates a CreateRequest.
func NormalizeCreateRequest(req CreateRequest, defaultSuffix, defaultRuntime string) (CreateRequest, string, error) {
	out := req
	out.Name = strings.TrimSpace(out.Name)
	if out.Name == "" {
		return out, "", core.ValidationError("name", "site name is required", "Enter a display name for the website.", nil)
	}
	if len(out.Name) > 80 {
		return out, "", core.ValidationError("name", "site name must be 80 characters or fewer", "Shorten the site name.", nil)
	}

	out.Slug = strings.ToLower(strings.TrimSpace(out.Slug))
	if out.Slug == "" {
		out.Slug = Slugify(out.Name)
	}
	if err := ValidateSlug(out.Slug); err != nil {
		return out, "", err
	}

	if strings.TrimSpace(out.DomainSuffix) == "" {
		out.DomainSuffix = defaultSuffix
	}
	if out.DomainSuffix == "" {
		out.DomainSuffix = ".localhost"
	}
	if err := ValidateDomainSuffix(out.DomainSuffix); err != nil {
		return out, "", err
	}
	domain := out.Slug + out.DomainSuffix
	if err := ValidateDomain(domain); err != nil {
		return out, "", err
	}

	if out.Kind == "" {
		out.Kind = KindWordPress
	}
	if err := ValidateKind(out.Kind); err != nil {
		return out, "", err
	}

	if strings.TrimSpace(out.RuntimeID) == "" {
		out.RuntimeID = defaultRuntime
	}
	if out.RuntimeID == "" {
		out.RuntimeID = "php-8.3"
	}
	if !strings.HasPrefix(out.RuntimeID, "php-") {
		return out, "", core.ValidationError("runtime_id", fmt.Sprintf("invalid runtime %q", out.RuntimeID), "Choose an installed PHP runtime such as 'php-8.3'.", nil)
	}

	if strings.TrimSpace(out.WPVersion) == "" {
		out.WPVersion = "latest"
	}
	if strings.TrimSpace(out.AdminUser) == "" {
		out.AdminUser = "admin"
	}
	if strings.TrimSpace(out.AdminEmail) == "" {
		out.AdminEmail = fmt.Sprintf("admin@%s.local", out.Slug)
	}
	return out, domain, nil
}

// DeriveDBIdentifiers deterministically builds MariaDB database name and username from slug and site ID.
func DeriveDBIdentifiers(slug, siteID string) (dbName, dbUser string) {
	safe := strings.ReplaceAll(slug, "-", "_")
	suffix := ""
	if len(siteID) >= 4 {
		suffix = siteID[len(siteID)-4:]
	}
	dbBase := safe
	if len(dbBase) > 36 {
		dbBase = dbBase[:36] + "_" + suffix
	}
	userBase := safe
	if len(userBase) > 24 {
		userBase = userBase[:24] + "_" + suffix
	}
	return "wp_" + dbBase, "u_" + userBase
}
