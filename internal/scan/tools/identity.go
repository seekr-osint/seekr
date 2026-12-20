package tools

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Identity is a generated sock-puppet persona (#416). Everything is created
// locally; nothing is registered anywhere.
type Identity struct {
	FirstName  string   `json:"first_name"`
	LastName   string   `json:"last_name"`
	Name       string   `json:"name"`
	Gender     string   `json:"gender"`
	Birthday   string   `json:"birthday"`
	Age        int      `json:"age"`
	Country    string   `json:"country"`
	City       string   `json:"city"`
	Occupation string   `json:"occupation"`
	Usernames  []string `json:"usernames"`
	Password   string   `json:"password"`
	Bio        string   `json:"bio"`
}

type locale struct {
	country string
	cities  []string
	male    []string
	female  []string
	last    []string
}

var locales = map[string]locale{
	"us": {"United States", []string{"Portland", "Austin", "Denver", "Columbus", "Raleigh", "Tucson", "Madison"},
		[]string{"James", "Michael", "Daniel", "Ryan", "Kevin", "Brian", "Jason", "Eric", "Tyler", "Nathan"},
		[]string{"Emily", "Sarah", "Jessica", "Ashley", "Megan", "Lauren", "Rachel", "Hannah", "Olivia", "Amber"},
		[]string{"Miller", "Davis", "Wilson", "Anderson", "Taylor", "Thomas", "Moore", "Martin", "Clark", "Lewis", "Walker", "Hall"}},
	"gb": {"United Kingdom", []string{"Leeds", "Bristol", "Sheffield", "Nottingham", "Leicester", "Brighton", "York"},
		[]string{"Oliver", "Harry", "George", "Jack", "Charlie", "Thomas", "Joshua", "William", "Daniel", "Samuel"},
		[]string{"Amelia", "Olivia", "Isla", "Emily", "Poppy", "Ella", "Lily", "Sophie", "Grace", "Chloe"},
		[]string{"Smith", "Jones", "Williams", "Brown", "Taylor", "Davies", "Evans", "Wright", "Walker", "Roberts", "Hughes"}},
	"de": {"Germany", []string{"Leipzig", "Dresden", "Hannover", "Nürnberg", "Bremen", "Freiburg", "Kassel"},
		[]string{"Lukas", "Jonas", "Leon", "Finn", "Felix", "Paul", "Jan", "Tim", "Niklas", "Moritz"},
		[]string{"Lena", "Anna", "Laura", "Julia", "Lea", "Sarah", "Hannah", "Marie", "Katharina", "Johanna"},
		[]string{"Müller", "Schmidt", "Schneider", "Fischer", "Weber", "Meyer", "Wagner", "Becker", "Hoffmann", "Koch", "Richter"}},
	"fr": {"France", []string{"Lyon", "Nantes", "Lille", "Bordeaux", "Rennes", "Grenoble", "Dijon"},
		[]string{"Lucas", "Hugo", "Louis", "Nathan", "Thomas", "Théo", "Julien", "Maxime", "Antoine", "Mathis"},
		[]string{"Emma", "Léa", "Chloé", "Manon", "Camille", "Inès", "Sarah", "Julie", "Pauline", "Clara"},
		[]string{"Martin", "Bernard", "Dubois", "Durand", "Lefebvre", "Moreau", "Laurent", "Simon", "Michel", "Garcia"}},
	"se": {"Sweden", []string{"Uppsala", "Västerås", "Örebro", "Linköping", "Umeå", "Lund", "Gävle"},
		[]string{"Erik", "Lars", "Karl", "Anders", "Johan", "Oskar", "Gustav", "Viktor", "Emil", "Axel"},
		[]string{"Anna", "Maria", "Elin", "Sara", "Emma", "Ida", "Linnea", "Frida", "Klara", "Maja"},
		[]string{"Andersson", "Johansson", "Karlsson", "Nilsson", "Eriksson", "Larsson", "Olsson", "Persson", "Svensson", "Lindberg"}},
}

var occupations = []string{
	"graphic designer", "nurse", "logistics coordinator", "teacher", "software tester", "barista",
	"accountant", "photographer", "physiotherapist", "student", "electrician", "marketing assistant",
	"bookkeeper", "dental assistant", "freelance translator", "warehouse supervisor",
}

var interests = []string{
	"hiking", "photography", "coffee", "board games", "cycling", "cooking", "running", "travel",
	"gardening", "indie music", "football", "reading", "yoga", "baking", "retro games", "film",
}

// Locales lists supported locale codes.
func Locales() []string { return []string{"us", "gb", "de", "fr", "se"} }

func randInt(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err)
	}
	return int(v.Int64())
}

func pick[T any](s []T) T { return s[randInt(len(s))] }

// asciiFold removes diacritics for usernames (Müller -> muller).
func asciiFold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		switch r {
		case 'ß':
			b.WriteString("ss")
			continue
		}
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// NewIdentity generates a random persona. gender is "male", "female" or ""
// (random); localeCode one of Locales() or "" (random).
func NewIdentity(localeCode, gender string) Identity {
	lc, ok := locales[strings.ToLower(localeCode)]
	if !ok {
		lc = locales[pick(Locales())]
	}
	if gender != "male" && gender != "female" {
		gender = pick([]string{"male", "female"})
	}
	first := pick(lc.male)
	if gender == "female" {
		first = pick(lc.female)
	}
	last := pick(lc.last)
	age := 21 + randInt(24)
	now := time.Now()
	bday := time.Date(now.Year()-age, time.Month(1+randInt(12)), 1+randInt(28), 0, 0, 0, 0, time.UTC)
	if bday.AddDate(age, 0, 0).After(now) {
		age--
	}
	f, l := asciiFold(first), asciiFold(last)
	yy := fmt.Sprintf("%02d", bday.Year()%100)
	usernames := []string{
		f + "." + l,
		f + l + yy,
		string(f[0]) + l + fmt.Sprint(10+randInt(89)),
		f + "_" + pick([]string{"draws", "runs", "reads", "cooks", "codes", "travels", "shoots"}),
		l + "." + f + fmt.Sprint(bday.Year()),
	}
	i1 := pick(interests)
	i2 := pick(interests)
	for i2 == i1 {
		i2 = pick(interests)
	}
	occ := pick(occupations)
	city := pick(lc.cities)
	return Identity{
		FirstName: first, LastName: last, Name: first + " " + last, Gender: strings.ToUpper(gender[:1]) + gender[1:],
		Birthday: bday.Format("2006-01-02"), Age: age, Country: lc.country, City: city, Occupation: occ,
		Usernames: usernames, Password: password(20),
		Bio: fmt.Sprintf("%s from %s. Into %s and %s.", strings.ToUpper(occ[:1])+occ[1:], city, i1, i2),
	}
}

func password(n int) string {
	const chars = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789-_.!?"
	b := make([]byte, n)
	for i := range b {
		b[i] = chars[randInt(len(chars))]
	}
	return string(b)
}
