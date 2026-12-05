package wordpress

import (
	"errors"
	"reflect"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/site"
)

func TestValidateWPEnvType(t *testing.T) {
	for _, ok := range []string{"", "local", "development", "staging", "production", "LOCAL"} {
		if _, err := ValidateWPEnvType(ok); err != nil {
			t.Errorf("ValidateWPEnvType(%q) unexpected err: %v", ok, err)
		}
	}
	for _, bad := range []string{"prod", "dev", "local;rm -rf"} {
		if _, err := ValidateWPEnvType(bad); !errors.Is(err, core.ErrValidation) {
			t.Errorf("ValidateWPEnvType(%q) err=%v, want ErrValidation", bad, err)
		}
	}
}

func TestBuildWPConfigSetCalls(t *testing.T) {
	calls := buildWPConfigSetCalls("woo-shop", site.WPConfigState{
		WPDebug:        true,
		WPDebugLog:     true,
		WPDebugDisplay: false,
		WPEnvType:      "development",
	})

	want := [][]string{
		{"config", "set", "WP_DEBUG", "true", "--raw", "--type=constant", "--path=/srv/sites/woo-shop/public"},
		{"config", "set", "WP_DEBUG_LOG", "/srv/sites/woo-shop/logs/debug.log", "--type=constant", "--path=/srv/sites/woo-shop/public"},
		{"config", "set", "WP_DEBUG_DISPLAY", "false", "--raw", "--type=constant", "--path=/srv/sites/woo-shop/public"},
		{"config", "set", "WP_ENVIRONMENT_TYPE", "development", "--type=constant", "--path=/srv/sites/woo-shop/public"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls mismatch:\ngot:  %#v\nwant: %#v", calls, want)
	}

	callsOff := buildWPConfigSetCalls("woo-shop", site.WPConfigState{
		WPDebug:        false,
		WPDebugLog:     false,
		WPDebugDisplay: false,
		WPEnvType:      "local",
	})
	wantLogOff := []string{"config", "set", "WP_DEBUG_LOG", "false", "--raw", "--type=constant", "--path=/srv/sites/woo-shop/public"}
	if !reflect.DeepEqual(callsOff[1], wantLogOff) {
		t.Fatalf("WP_DEBUG_LOG off args = %#v, want %#v", callsOff[1], wantLogOff)
	}
}
