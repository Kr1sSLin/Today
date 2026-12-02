package shared

import "testing"

func TestMeta(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{name: "AppName", got: AppName, want: "今天"},
		{name: "Milestone", got: Milestone, want: "M1"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
