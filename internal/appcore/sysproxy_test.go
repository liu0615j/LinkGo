package appcore

import "testing"

func TestBypassOverride(t *testing.T) {
	if got := bypassOverride(""); got != "<local>;127.0.0.1;localhost" {
		t.Fatalf("空原值: %q", got)
	}
	if got := bypassOverride("*.example.com;127.0.0.1"); got != "*.example.com;127.0.0.1;<local>;localhost" {
		t.Fatalf("保留原有项: %q", got)
	}
	if got := bypassOverride("<LOCAL>;localhost;127.0.0.1"); got != "<LOCAL>;localhost;127.0.0.1" {
		t.Fatalf("不重复添加: %q", got)
	}
}
