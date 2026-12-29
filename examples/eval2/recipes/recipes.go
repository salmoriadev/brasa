// Package recipes changes the amounts of a recipe to serve more or fewer people.
package recipes

import (
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

var amount = regexp.MustCompile(`\b\d+(?:[./]\d+)? ?(?:kg|g|ml|l|cups?|spoons?)\b`)

// Scale multiplies the amounts found in the text. Other numbers, such as times
// and temperatures, stay the same.
func Scale(text string, factor float64) string {
	return amount.ReplaceAllStringFunc(text, func(found string) string {
		parts := regexp.MustCompile(`^(\d+)(?:([./])(\d+))? ?([a-z]+)$`).FindStringSubmatch(found)
		if parts == nil {
			return found
		}
		return number(quantity(parts[1], parts[2], parts[3])*factor) + " " + parts[4]
	})
}

// quantity understands 3, 2.5 and 1/2.
func quantity(whole, separator, rest string) float64 {
	n, _ := strconv.ParseFloat(whole, 64)
	switch separator {
	case ".":
		n, _ = strconv.ParseFloat(whole+"."+rest, 64)
	case "/":
		if d, _ := strconv.ParseFloat(rest, 64); d > 0 {
			n /= d
		}
	}
	return n
}

func number(n float64) string {
	return strconv.FormatFloat(math.Round(n*100)/100, 'f', -1, 64)
}

type recipe struct {
	servings int
	text     string
}

// New returns the service with some recipes.
func New() http.Handler {
	recipes := map[string]recipe{
		"bread": {8, "Mix 500 g of flour, 10 g of salt and 7 g of yeast. Add 320 ml of water and 2 spoons of oil. " +
			"Knead for 10 minutes, rest for 1 hour and bake for 35 minutes at 220 degrees."},
		"pancakes": {4, "Beat 2 eggs with 1/2 cup of sugar and 1.5 cups of milk. Add 2 cups of flour and 1 spoon of baking powder. " +
			"Melt 30 g of butter and fry each one for 2 minutes."},
		"beans": {6, strings.Repeat("Soak 1 kg of beans in 3 l of water. Fry 150 g of bacon with 2 spoons of garlic. "+
			"Cook for 40 minutes with 1/4 cup of parsley and 5 g of salt. ", 3)},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /recipes/{name}", func(w http.ResponseWriter, r *http.Request) {
		found, ok := recipes[r.PathValue("name")]
		if !ok {
			http.Error(w, "recipe not found", http.StatusNotFound)
			return
		}
		servings, err := strconv.Atoi(r.URL.Query().Get("servings"))
		if err != nil || servings < 1 || servings > 1000 {
			http.Error(w, "invalid servings", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, Scale(found.text, float64(servings)/float64(found.servings)))
	})
	return mux
}
