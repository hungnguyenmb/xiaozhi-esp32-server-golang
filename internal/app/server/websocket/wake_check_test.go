package websocket

import "testing"

func TestMatchCascadeWakeWord(t *testing.T) {
	keywords := []cascadeKeywordEntry{
		{Phrase: "hi thằng em", Enabled: true},
		{Phrase: "hello thằng em", Enabled: true},
		{Phrase: "okay thằng em", Enabled: true},
		{Phrase: "chào thằng em", Enabled: false},
	}

	tests := []struct {
		name       string
		transcript string
		wantMatch  bool
		wantPhrase string
	}{
		{"exact hi", "Hi thằng em", true, "hi thằng em"},
		{"vietnamese asr hai", "hai thằng em", true, "hi thằng em"},
		{"vietnamese asr hay", "hay thằng em", true, "hi thằng em"},
		{"with trailing oi", "hai thằng em ơi", true, "hi thằng em"},
		{"hello split", "hê lô thằng em", true, "hello thằng em"},
		{"okay vietnamese", "ô kê thằng em", true, "okay thằng em"},
		{"slight phonetic slip", "hi thắng em", true, "hi thằng em"},
		{"unrelated short hai", "hai nghìn đồng", false, ""},
		{"unrelated hay qua", "hay quá bạn ơi", false, ""},
		{"no prefix normal speech", "hôm nay trời đẹp quá", false, ""},
		{"too long sentence", "hai thằng em hôm qua đi chơi ngoài phố rồi về muộn lắm luôn", false, ""},
		{"disabled keyword", "chào thằng em", false, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotMatch, gotPhrase := matchCascadeWakeWord(tc.transcript, keywords)
			if gotMatch != tc.wantMatch {
				t.Fatalf("transcript=%q: got match=%v (%q), want %v", tc.transcript, gotMatch, gotPhrase, tc.wantMatch)
			}
			if tc.wantMatch && gotPhrase != tc.wantPhrase {
				t.Fatalf("transcript=%q: got phrase=%q, want %q", tc.transcript, gotPhrase, tc.wantPhrase)
			}
		})
	}
}
