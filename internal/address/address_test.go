package address

import "testing"

func TestNormalize(t *testing.T) {
	tests := []struct{ location, want string }{
		{"Birger Jarlsgatan 92, 114 20 Stockholm", "Birger Jarlsgatan 92, 114 20 Stockholm"},
		{"Birger Jarlsgatan 98, 114 20 Stockholm, Sweden", "Birger Jarlsgatan 98, 114 20 Stockholm"},
		{"Helige Nikolai ortodoxa kyrka, Bellmansgatan 13, 118 47 Stockholm, Sweden", "Helige Nikolai ortodoxa kyrka, Bellmansgatan 13, 118 47 Stockholm"},
		{"Karolinska University Hospital Huddinge, Hälsovägen 13, Blickagången 20, 141 57 Huddinge, Sweden", "Karolinska University Hospital Huddinge, Hälsovägen 13, 141 57 Huddinge"},
		{" Bägerstavägen 68, Enskede", "Bägerstavägen 68, 120 47 Enskede Gård"},
		{"Bägerstavägen 68, 120 47 Enskede Gård, Sweden", "Bägerstavägen 68, 120 47 Enskede Gård"},
		{"Borgs kyrka, 605 97 Norrköping", "Borgs kyrka, 605 97 Norrköping"},
		{"Södertälje", "Södertälje"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := Normalize(tt.location); got != tt.want {
			t.Errorf("Normalize(%q) = %q, want %q", tt.location, got, tt.want)
		}
	}
}
