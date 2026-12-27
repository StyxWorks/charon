package domainname

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMatchZone(t *testing.T) {
	tests := []struct {
		name    string
		domain  string
		filters []string
		index   int // -1 for no match
		zone    string
	}{
		{"exact", "example.com", []string{"example.com"}, 0, "example.com"},
		{"wildcard domain matches its parent", "*.example.com", []string{"example.com"}, 0, "example.com"},
		{"filter does not cover subdomains", "foo.example.com", []string{"example.com"}, -1, ""},
		{"wildcard filter covers a subdomain", "app.example.com", []string{"*.example.com"}, 0, "example.com"},
		{"wildcard filter covers a deep subdomain", "deep.sub.example.com", []string{"*.example.com"}, 0, "example.com"},
		{"wildcard filter covers its parent", "example.com", []string{"*.example.com"}, 0, "example.com"},
		{"wildcard filter needs a label boundary", "badexample.com", []string{"*.example.com"}, -1, ""},
		{"exact beats an earlier wildcard and catch-all", "app.example.com", []string{"", "*.example.com", "app.example.com"}, 2, "app.example.com"},
		{"wildcard beats an earlier catch-all", "www.example.com", []string{" ", "*.example.com"}, 1, "example.com"},
		{"first of equal filters", "example.com", []string{"example.com", "example.com"}, 0, "example.com"},
		{"catch-all uses the domain as the zone", "*.App.Other.Test", []string{"example.com", " "}, 1, "app.other.test"},
		{"list with spaces and empty entries", "example.org", []string{" , Example.COM , example.org. ,"}, 0, "example.org"},
		{"mixed list, wildcard entry", "sub.other.com", []string{"example.com, *.other.com"}, 0, "other.com"},
		{"only separators is not a catch-all", "example.com", []string{",,,"}, -1, ""},
		{"no filters", "example.com", nil, -1, ""},
		{"international filter, exact", "xn--e1afmkfd.xn--p1ai", []string{"ПРИМЕР.рф"}, 0, "xn--e1afmkfd.xn--p1ai"},
		{"international filter, wildcard", "app.xn--e1afmkfd.xn--p1ai", []string{"*.пример.рф"}, 0, "xn--e1afmkfd.xn--p1ai"},
		{"international domain", "*.пример.рф", []string{"xn--e1afmkfd.xn--p1ai"}, 0, "xn--e1afmkfd.xn--p1ai"},
		{"invalid entry is ignored", "example.com", []string{"xn--\u00fc.com, example.com"}, 0, "example.com"},
		{"invalid domain matches nothing", "xn--\u00fc.com", []string{""}, -1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			index, zone := MatchZone(tt.domain, tt.filters)
			assert.Equal(t, tt.index, index)
			assert.Equal(t, tt.zone, zone)
		})
	}
}
