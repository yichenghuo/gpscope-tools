package discovery

import (
	"reflect"
	"strings"
	"testing"
)

func TestExtract(t *testing.T) {
	text := "See @Example_Group, https://t.me/example_group/21 and (t.me/s/Example_News/45). " +
		"链接：telegram.me/joinchat/Example_Hash-1，tg://join?invite=Example_Hash-1；" +
		"tg:join?invite=example_Hash-1 https://t.me/+Example_Hash-1 " +
		"tg://resolve?post=9&domain=Example_Forum"
	want := []Link{
		{Username, "example_group"}, {Username, "example_news"},
		{Invite, "Example_Hash-1"}, {Invite, "example_Hash-1"},
		{Username, "example_forum"},
	}
	if got := Extract(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("Extract() = %+v, want %+v", got, want)
	}
}

func TestParseSeed(t *testing.T) {
	for _, seed := range []string{
		" Example_Group ", "@Example_Group", "t.me/Example_Group/",
		"http://telegram.dog/Example_Group/12", "https://www.telegram.me/Example_Group/12/34?single",
		"tg:resolve?domain=Example_Group", "https://t.me/s/Example_Group",
	} {
		if got, err := ParseSeed(seed); err != nil || got != (Link{Username, "example_group"}) {
			t.Errorf("ParseSeed(%q) = %+v, %v", seed, got, err)
		}
	}
}

func TestRejectUnrelatedOrInvalidReferences(t *testing.T) {
	for _, s := range []string{
		"", "just words", "example@example.org", "bad-t.me/example_group", "sub.t.me/example_group",
		"https://example.org/t.me/example_group", "https://t.me@example.org/example_group",
		"https://example.org/?q=@example_group", "t.me/share/url?url=t.me/example_group",
		"t.me/+1234567890", "t.me/c/12/13", "t.me/addstickers/example_set", "t.me/joinchat/",
		"tg://join?invite=ExampleHash&invite=SecondHash", "https://t.me/example_group%2F12",
		"t.me/+" + strings.Repeat("x", 129), "@" + strings.Repeat("x", 33),
	} {
		if _, err := ParseSeed(s); err == nil {
			t.Errorf("accepted invalid seed %q", s)
		}
		if got := Extract(s); len(got) != 0 {
			t.Errorf("Extract(%q) = %+v", s, got)
		}
	}
}
