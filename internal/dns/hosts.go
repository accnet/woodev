package dns

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/fsutil"
)

const (
	HostsBlockBegin = "# woodev begin"
	HostsBlockEnd   = "# woodev end"
)

// RenderHostsBlock formats the managed hosts file block for .test domains (never emits .localhost entries).
func RenderHostsBlock(domains []string) string {
	seen := make(map[string]bool)
	var testDomains []string
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || !strings.HasSuffix(d, ".test") || seen[d] {
			continue
		}
		seen[d] = true
		testDomains = append(testDomains, d)
	}
	if len(testDomains) == 0 {
		return ""
	}
	sort.Strings(testDomains)
	var b strings.Builder
	b.WriteString(HostsBlockBegin + "\n")
	for _, d := range testDomains {
		fmt.Fprintf(&b, "127.0.0.1 %s\n", d)
	}
	b.WriteString(HostsBlockEnd + "\n")
	return b.String()
}

// ApplyHostsBlockToContent replaces ONLY the content between `# woodev begin` and `# woodev end`,
// preserving every line outside the markers verbatim (DNS-01 AC).
func ApplyHostsBlockToContent(existing string, domains []string) string {
	block := RenderHostsBlock(domains)
	lines := strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n")

	var before, after []string
	inBlock := false
	foundBlock := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == HostsBlockBegin {
			inBlock = true
			foundBlock = true
			continue
		}
		if inBlock && trimmed == HostsBlockEnd {
			inBlock = false
			continue
		}
		if inBlock {
			continue
		}
		if !foundBlock {
			before = append(before, line)
		} else {
			after = append(after, line)
		}
	}

	// Trim trailing blank lines from before so repeated applies stay clean and idempotent.
	for len(before) > 0 && before[len(before)-1] == "" {
		before = before[:len(before)-1]
	}
	// Trim leading blank lines from after.
	for len(after) > 0 && after[0] == "" {
		after = after[1:]
	}

	var out strings.Builder
	if len(before) > 0 {
		out.WriteString(strings.Join(before, "\n"))
		out.WriteString("\n")
	}
	if block != "" {
		if len(before) > 0 {
			out.WriteString("\n")
		}
		out.WriteString(block)
	}
	if len(after) > 0 {
		if block != "" {
			out.WriteString("\n")
		}
		out.WriteString(strings.Join(after, "\n"))
		if !strings.HasSuffix(out.String(), "\n") {
			out.WriteString("\n")
		}
	}
	return out.String()
}

// ApplyHostsBlockToFile atomically updates the managed block in hostsFile (only invoked explicitly by `sudo woodev hosts apply`).
func ApplyHostsBlockToFile(hostsFile string, domains []string) error {
	raw, err := os.ReadFile(hostsFile)
	if err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot read hosts file %s", hostsFile), "Run with elevated permissions only when applying .test domains.", err)
	}
	updated := ApplyHostsBlockToContent(string(raw), domains)
	if updated == string(raw) {
		return nil
	}
	if err := fsutil.AtomicWrite(hostsFile, []byte(updated), 0o644); err != nil {
		return core.ExternalError("fs", fmt.Sprintf("cannot update hosts file %s", hostsFile), "Check write permissions on hosts file.", err)
	}
	return nil
}

// RenderWindowsHostsHelperPS1 generates an idempotent PowerShell script updating Windows hosts for .test domains (WSL2).
func RenderWindowsHostsHelperPS1(domains []string) string {
	block := strings.TrimRight(RenderHostsBlock(domains), "\n")
	return fmt.Sprintf(`# Run in an elevated PowerShell window (Run as Administrator) on Windows to sync WooDev .test domains.
$hostsPath = "$env:SystemRoot\System32\drivers\etc\hosts"
$begin = "%s"
$end   = "%s"
$newBlock = @"
%s
"@

$content = Get-Content -Path $hostsPath -Raw -ErrorAction Stop
$pattern = "(?ms)\r?\n?$([regex]::Escape($begin)).*?$([regex]::Escape($end))\r?\n?"
$cleaned = [regex]::Replace($content, $pattern, "").TrimEnd()
$nl = [Environment]::NewLine
if ($newBlock.Trim() -ne "") {
    $updated = $cleaned + $nl + $nl + $newBlock + $nl
} else {
    $updated = $cleaned + $nl
}
Set-Content -Path $hostsPath -Value $updated -Encoding ASCII -NoNewline
Write-Host "Updated Windows hosts cleanly for WooDev .test domains." -ForegroundColor Green
`, HostsBlockBegin, HostsBlockEnd, block)
}
