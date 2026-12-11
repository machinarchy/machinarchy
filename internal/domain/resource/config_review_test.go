package resource

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestConfigReviewValidate(t *testing.T) {
	valid := ConfigReview{URL: "https://git.example.com/ops/config/pull/42", Approvers: []string{"alice", "bob"}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	many := make([]string, MaxConfigReviewers+1)
	for i := range many {
		many[i] = fmt.Sprint(i)
	}
	url := func(value string) ConfigReview { return ConfigReview{URL: value, Approvers: valid.Approvers} }
	names := func(values ...string) ConfigReview { return ConfigReview{URL: valid.URL, Approvers: values} }
	for name, review := range map[string]ConfigReview{
		"no url":            url(""),
		"http":              url("http://git.example.com/pull/1"),
		"no host":           url("https:///pull/1"),
		"relative":          url("git.example.com/pull/1"),
		"user information":  url("https://token@git.example.com/pull/1"),
		"query":             url("https://git.example.com/pull/1?token=secret"),
		"empty query":       url("https://git.example.com/pull/1?"),
		"fragment":          url("https://git.example.com/pull/1#secret"),
		"control character": url("https://git.example.com/pull/1\n"),
		"long url":          url("https://git.example.com/" + strings.Repeat("a", 512)),
		"no approver":       names(),
		"too many":          names(many...),
		"empty name":        names(""),
		"blank name":        names("  "),
		"long name":         names(strings.Repeat("a", 129)),
		"newline in name":   names("alice\nbob"),
		"invalid UTF-8":     names("\xff"),
		"repeated":          names("alice", "alice"),
	} {
		err := review.Validate()
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: err = %v", name, err)
		} else if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "token@") {
			t.Errorf("%s: the message quotes the input: %v", name, err)
		}
	}
}
