package stringx_test

import (
	"testing"

	"github.com/opentoys/pkg/stringx"
)

func TestUnderscoreName(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		in   string
		want string
	}{
		{name: "empty string", in: "", want: ""},
		{name: "single lowercase word", in: "user", want: "user"},
		{name: "single uppercase word", in: "User", want: "user"},
		{name: "lower camelCase", in: "userName", want: "user_name"},
		{name: "upper PascalCase", in: "UserProfileInfo", want: "user_profile_info"},
		{name: "already snake_case", in: "user_profile_info", want: "user_profile_info"},
		{name: "consecutive uppercase letters (acronym)", in: "UserID", want: "user_id"},
		{name: "acronym at the beginning", in: "HTTPServer", want: "http_server"},
		{name: "string with numbers", in: "user2FAStatus", want: "user2_fa_status"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stringx.UnderscoreName(tt.in)
			if got != tt.want {
				t.Errorf("UnderscoreName(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestCamelName(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		in     string
		pascal bool
		want   string
	}{
		{name: "empty string with lower camel", in: "", pascal: false, want: ""},
		{name: "empty string with pascal", in: "", pascal: true, want: ""},
		{name: "single word lower camel", in: "user", pascal: false, want: "user"},
		{name: "single word pascal", in: "user", pascal: true, want: "User"},
		{name: "standard snake_case to lower camelCase", in: "user_profile_info", pascal: false, want: "userProfileInfo"},
		{name: "standard snake_case to PascalCase", in: "user_profile_info", pascal: true, want: "UserProfileInfo"},
		{name: "consecutive underscores", in: "user__first___name", pascal: false, want: "userFirstName"},
		{name: "leading and trailing underscores", in: "_user_name_", pascal: false, want: "userName"},
		{name: "leading and trailing underscores with pascal", in: "_user_name_", pascal: true, want: "UserName"},
		{name: "only underscores", in: "___", pascal: true, want: ""},
		{name: "uppercase snake_case (e.g. SQL column or constant)", in: "HTTP_SERVER_PORT", pascal: false, want: "httpServerPort"},
		{name: "snake_case with numbers", in: "user_2fa_status", pascal: true, want: "User2faStatus"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stringx.CamelName(tt.in, tt.pascal)
			if got != tt.want {
				t.Errorf("CamelName(%q, %v) = %q, want %q", tt.in, tt.pascal, got, tt.want)
			}
		})
	}
}
