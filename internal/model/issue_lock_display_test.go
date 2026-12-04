package model

import (
	"strings"
	"testing"
)

func TestIssueLockDisplayValidation(t *testing.T) {
	for _, v := range []IssueLockDisplay{
		{}, {Vendor: "other"}, {Vendor: "openai", Host: "node-1", Account: "abc*yz@ex*.com"},
		{Vendor: "anthropic", Host: "Node_2", Account: "di*@sk*.ltd"},
		{Vendor: "google", Host: strings.Repeat("a", 40), Account: "a*@ex*." + strings.Repeat("a", 33)},
		{Account: "*@*.io"},
	} {
		if !v.Valid() {
			t.Errorf("valid display refused: %+v", v)
		}
	}
	for _, v := range []IssueLockDisplay{
		{Vendor: "admin"}, {Vendor: strings.Repeat("a", 41)},
		{Host: strings.Repeat("a", 41)}, {Host: "node.example.com"}, {Host: "/home/node"},
		{Host: "node\n"}, {Host: "nöde"}, {Host: "-node"},
		{Account: "alice@example.com"}, {Account: "alice@ex*.com"}, {Account: "alice*@ex*.com"},
		{Account: "al*e@ex*.com"}, {Account: "ali*ce@example.com"}, {Account: "al**@ex*.com"},
		{Account: "al*@example*.com"}, {Account: "al*@ex*.com/path"}, {Account: "al*@ex*.com\n"},
		{Account: "a*@ex*." + strings.Repeat("a", 34)},
	} {
		if v.Valid() {
			t.Errorf("invalid display accepted: %+v", v)
		}
	}
}
