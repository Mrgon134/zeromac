package project

import "testing"

func TestParseGitHubRemote(t *testing.T) {
	cases := map[string]string{
		"git@github.com:acme/demo.git":                "acme/demo",
		"git@github.com:acme/demo":                    "acme/demo",
		"ssh://git@github.com/acme/demo.git":          "acme/demo",
		"https://github.com/acme/demo.git":            "acme/demo",
		"https://github.com/acme/demo":                "acme/demo",
		"https://github.com/acme/demo/":               "acme/demo",
		"https://user:token@github.com/acme/demo.git": "acme/demo",
		"  https://github.com/acme/my.repo.git\r\n":   "acme/my.repo",
		"git://github.com/acme/demo.git":              "acme/demo",
		"https://gitlab.com/acme/demo.git":            "",
		"C:\\Users\\me\\demo":                         "",
	}
	for in, want := range cases {
		if got := ParseGitHubRemote(in); got != want {
			t.Errorf("ParseGitHubRemote(%q) = %q, want %q", in, got, want)
		}
	}
}
