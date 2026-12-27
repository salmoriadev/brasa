package address

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestParse(t *testing.T) {
	palmeiras := Address{
		Street: "Rua das Palmeiras", Number: "120", Unit: "Apto 42",
		District: "Centro", City: "Florianópolis", State: "SC", PostalCode: "88010-120",
	}
	noUnit := palmeiras
	noUnit.Unit = ""

	tests := []struct {
		name  string
		label string
		want  Address
	}{
		{"complete", "Rua das Palmeiras, 120 - Apto 42\nCentro - Florianópolis/SC\n88010-120", palmeiras},
		{"without unit", "Rua das Palmeiras, 120\nCentro - Florianópolis/SC\n88010-120", noUnit},
		{"postal code without hyphen", "Rua das Palmeiras, 120\nCentro - Florianópolis/SC\n88010120", noUnit},
		{"lower case state", "Rua das Palmeiras, 120\nCentro - Florianópolis/sc\n88010-120", noUnit},
		{"windows line endings", "Rua das Palmeiras, 120 - Apto 42\r\nCentro - Florianópolis/SC\r\n88010-120\r\n", palmeiras},
		{"windows line endings without unit", "Rua das Palmeiras, 120\r\nCentro - Florianópolis/SC\r\n88010-120", noUnit},
		{"repeated spaces and tabs", "  Rua  das\tPalmeiras,120  -  Apto   42 \n\tCentro  -  Florianópolis/SC \n  88010-120  ", palmeiras},
		{"blank lines between parts", "Rua das Palmeiras, 120\n\nCentro - Florianópolis/SC\n\n88010-120", noUnit},
		{"recipient and country around it", "Maria Souza\nRua das Palmeiras, 120 - Apto 42\nCentro - Florianópolis/SC\n88010-120\nBrasil", palmeiras},
		{
			"first of two addresses",
			"Rua das Palmeiras, 120\nCentro - Florianópolis/SC\n88010-120\nRua B, 9\nSul - Bauru/SP\n17010-000",
			noUnit,
		},
		{
			"incomplete address before a complete one",
			"Rua B, 9\nSul - Bauru/SP\nRua das Palmeiras, 120\nCentro - Florianópolis/SC\n88010-120",
			noUnit,
		},
		{
			"no building number", "Rodovia BR-101, s/n\nZona Rural - Itajaí/SC\n88300-000",
			Address{Street: "Rodovia BR-101", Number: "S/N", District: "Zona Rural", City: "Itajaí", State: "SC", PostalCode: "88300-000"},
		},
		{
			"number with a letter", "Rua Sete, 15b\nSul - Bauru/SP\n17010-000",
			Address{Street: "Rua Sete", Number: "15B", District: "Sul", City: "Bauru", State: "SP", PostalCode: "17010-000"},
		},
		{
			"hyphens inside names", "Rua Pará-Mirim, 7 - Bloco B - Apto 12\nJardim Pró-Lar - Quadra 3 - Embu-Guaçu/SP\n06900-000",
			Address{
				Street: "Rua Pará-Mirim", Number: "7", Unit: "Bloco B - Apto 12",
				District: "Jardim Pró-Lar - Quadra 3", City: "Embu-Guaçu", State: "SP", PostalCode: "06900-000",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.label)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got != tt.want {
				t.Errorf("Parse = %+v\nwant    %+v", got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name  string
		label string
		want  error
	}{
		{"empty", "", ErrFormat},
		{"no street number", "Rua das Palmeiras\nCentro - Florianópolis/SC\n88010-120", ErrFormat},
		{"no district", "Rua das Palmeiras, 120\nFlorianópolis/SC\n88010-120", ErrFormat},
		{"no postal code", "Rua das Palmeiras, 120\nCentro - Florianópolis/SC", ErrFormat},
		{"short postal code", "Rua das Palmeiras, 120\nCentro - Florianópolis/SC\n88010-12", ErrFormat},
		{"long postal code", "Rua das Palmeiras, 120\nCentro - Florianópolis/SC\n88010-1200", ErrFormat},
		{"text after postal code", "Rua das Palmeiras, 120\nCentro - Florianópolis/SC\n88010-120 Brasil", ErrFormat},
		{"one line", "Rua das Palmeiras, 120 Centro - Florianópolis/SC 88010-120", ErrFormat},
		{"long state", "Rua das Palmeiras, 120\nCentro - Florianópolis/SCX\n88010-120", ErrFormat},
		{"unknown state", "Rua das Palmeiras, 120\nCentro - Florianópolis/XX\n88010-120", ErrState},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(tt.label)
			if !errors.Is(err, tt.want) {
				t.Errorf("Parse error = %v, want %v", err, tt.want)
			}
			if got != (Address{}) {
				t.Errorf("Parse = %+v with an error, want the zero value", got)
			}
		})
	}
}

func TestParseAcceptsEveryState(t *testing.T) {
	all := strings.Fields("AC AL AM AP BA CE DF ES GO MA MG MS MT PA PB PE PI PR RJ RN RO RR RS SC SE SP TO")
	for _, state := range all {
		got, err := Parse("Rua Um, 1\nCentro - Cidade/" + state + "\n01000-000")
		if err != nil || got.State != state {
			t.Errorf("state %s: got %q, %v", state, got.State, err)
		}
	}
}

func TestParseConcurrently(t *testing.T) {
	labels := map[string]string{
		"Rua Um, 1\nCentro - Santos/SP\n11010-000":   "11010-000",
		"Rua Dois, 2\nCentro - Olinda/PE\n53010-000": "53010-000",
	}
	var wg sync.WaitGroup
	for label, want := range labels {
		for range 4 {
			wg.Go(func() {
				for range 50 {
					if got, err := Parse(label); err != nil || got.PostalCode != want {
						t.Errorf("Parse = %q, %v, want %q", got.PostalCode, err, want)
						return
					}
				}
			})
		}
	}
	wg.Wait()
}

func BenchmarkParse(b *testing.B) {
	labels := []string{
		"Maria Souza\nRua das Palmeiras, 120 - Apto 42\nCentro - Florianópolis/SC\n88010-120\nBrasil",
		"Avenida Paulista, 1578\nBela Vista - São Paulo/SP\n01310200",
		"João Pereira\r\nRodovia BR-101, s/n\r\nZona Rural - Itajaí/SC\r\n88300-000\r\n",
		"Rua Pará-Mirim, 7 - Bloco B - Apto 12\nJardim Pró-Lar - Embu-Guaçu/SP\n06900-000",
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, label := range labels {
			if _, err := Parse(label); err != nil {
				b.Fatal(err)
			}
		}
	}
}
