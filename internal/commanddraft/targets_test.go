package commanddraft

import "testing"

func TestMatch(t *testing.T) {
	for _, tc := range []struct {
		query, title string
		want         bool
	}{
		{"скинуть денег маме", "Скинуть 10к маме", true},
		{"скинуть денег маме", "Скинуть деньги папе", false},
		{"скинуть 12к маме", "Скинуть 10к маме", false},
		{"счёт", "Оплатить счет!", true},
		{"хлеб", "Хлебница", false},
		{"", "Молоко", true},
	} {
		if Match(tc.query, tc.title) != tc.want {
			t.Errorf("%q vs %q", tc.query, tc.title)
		}
	}
}
