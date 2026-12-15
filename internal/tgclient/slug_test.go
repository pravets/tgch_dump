package tgclient

import "testing"

func TestSlug(t *testing.T) {
	if got := Slug(Channel{ID: 7, Username: "pravets_it"}); got != "pravets_it" {
		t.Fatalf("got %q", got)
	}
	if got := Slug(Channel{ID: 7}); got != "id7" {
		t.Fatalf("got %q", got)
	}
}

func TestParseInvite(t *testing.T) {
	for _, in := range []string{"t.me/+AbCdEf", "https://t.me/+AbCdEf", "tg://join?invite=AbCdEf"} {
		if h, ok := ParseInvite(in); !ok || h != "AbCdEf" {
			t.Fatalf("%q -> %q %v", in, h, ok)
		}
	}
	if _, ok := ParseInvite("@pravets_it"); ok {
		t.Fatal("username is not invite")
	}
}
