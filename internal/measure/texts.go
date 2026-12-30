package measure

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// checkText asks for a word that the smallest models give back, so that a wrong answer is the engine's and not theirs.
func checkText(lang string) (question, want string) {
	if lang == "fr" {
		return "Écris le mot orange, et rien d'autre.", "orange"
	}
	return "Write the word orange, and nothing else.", "orange"
}

// The three writings differ from one another: a setting that guesses the words from the ones already seen must not win on
// a text that it has just written. Each asks for more than the 256 tokens that are timed.
var (
	writeEN = []string{
		"Tell how a mountain village prepares its yearly music festival, from the first meeting to the last song, in about 500 words.",
		"Explain to a beginner how to grow tomatoes on a balcony, from the seed to the harvest, in about 500 words.",
		"Compare travelling by night train and by plane between two distant cities: cost, comfort, time and environment, in about 500 words.",
	}
	writeFR = []string{
		"Raconte comment un village de montagne prépare son festival de musique annuel, de la première réunion à la dernière chanson, en 500 mots environ.",
		"Explique à un débutant comment cultiver des tomates sur un balcon, de la graine à la récolte, en 500 mots environ.",
		"Compare le train de nuit et l'avion entre deux villes éloignées : prix, confort, durée et environnement, en 500 mots environ.",
	}
	codeEN = []string{
		"Write a Python class that manages the loans of a small library: add a book, lend it, return it, list the late ones. Add docstrings and type hints.",
		"Write a Python program that reads a CSV file of temperatures by town and prints the average, the lowest and the highest value of each town. Handle the invalid lines.",
		"Write a Python module that finds the shortest path in a maze given as a list of strings, with an example and unit tests.",
	}
	codeFR = []string{
		"Écris une classe Python qui gère les prêts d'une petite bibliothèque : ajouter un livre, le prêter, le rendre, lister les retards. Ajoute les docstrings et les annotations de type.",
		"Écris un programme Python qui lit un fichier CSV de températures par ville et affiche la moyenne, le minimum et le maximum de chaque ville. Traite les lignes invalides.",
		"Écris un module Python qui trouve le plus court chemin dans un labyrinthe donné par une liste de chaînes, avec un exemple et des tests unitaires.",
	}
)

func writeText(s Step) string {
	texts := writeEN
	switch {
	case s.Item == Code && s.Lang == "fr":
		texts = codeFR
	case s.Item == Code:
		texts = codeEN
	case s.Lang == "fr":
		texts = writeFR
	}
	return texts[max(s.Pass-1, 0)%len(texts)]
}

// words gives n words without meaning, always the same for the same seeds. The first ones do not depend on n.
func words(n int, seed1, seed2 uint64) []string {
	const consonants, vowels = "bdfgklmnprstvz", "aeiou"
	rng := rand.New(rand.NewPCG(seed1, seed2))
	out := make([]string, n)
	for i := range out {
		var w []byte
		for range 2 + rng.IntN(3) {
			w = append(w, consonants[rng.IntN(len(consonants))], vowels[rng.IntN(len(vowels))])
		}
		out[i] = string(w)
	}
	return out
}

// readText differs from its first words at each pass and for each target, so that nothing can come from a cache.
func readText(s Step, target, n int) string {
	text := strings.Join(words(n, uint64(target), uint64(s.Pass)), " ")
	if s.Lang == "fr" {
		return text + "\n\nLes mots ci-dessus n'ont aucun sens. Oublie-les et décris en quelques phrases un matin au bord de la mer."
	}
	return text + "\n\nThe words above mean nothing. Forget them and describe a morning by the sea in a few sentences."
}

// depths are where the codes are hidden, in % of the text.
var depths = []int{8, 30, 50, 72, 92}

// digitGaps are the separators inside a number.
var digitGaps = regexp.MustCompile(`(\d)[ .,'\x{00a0}\x{202f}]`)

// hiddenCodes are five different numbers of five digits, the same for every model.
func hiddenCodes(s Step, window int) []string {
	rng := rand.New(rand.NewPCG(uint64(window), uint64(1000+s.Pass)))
	var codes []string
	for len(codes) < len(depths) {
		if code := strconv.Itoa(10000 + rng.IntN(90000)); !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	return codes
}

func needlesText(s Step, window, n int) string {
	hide, ask := "\n\nNote to keep: locker %d opens with %s.\n\n",
		"\n\nAmong these words without meaning, five notes give what opens the lockers 1 to 5. Write the five numbers that open them, one per line, and nothing else."
	if s.Lang == "fr" {
		hide, ask = "\n\nNote à garder : le casier %d s'ouvre avec %s.\n\n",
			"\n\nParmi ces mots sans signification, cinq notes disent ce qui ouvre les casiers 1 à 5. Écris les cinq nombres qui les ouvrent, un par ligne, et rien d'autre."
	}
	filler := words(n, uint64(window), uint64(s.Pass))
	var b strings.Builder
	from := 0
	for i, code := range hiddenCodes(s, window) {
		to := n * depths[i] / 100
		b.WriteString(strings.Join(filler[from:to], " "))
		fmt.Fprintf(&b, hide, i+1, code)
		from = to
	}
	b.WriteString(strings.Join(filler[from:], " "))
	b.WriteString(ask)
	return b.String()
}
