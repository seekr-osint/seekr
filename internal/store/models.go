package store

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// Person kinds.
const (
	KindTarget     = "target"
	KindSockPuppet = "sockpuppet" // fake identities used by the investigator (#416)
)

// Item kinds. Items are the typed facts attached to a person.
var ItemKinds = []string{
	"email", "phone", "username", "ip", "address", "domain", "website",
	"occupation", "education", "hobby", "club", "vehicle", "crypto",
	"document", "location", "other",
}

// Item statuses.
const (
	ItemConfirmed = "confirmed"
	ItemSuggested = "suggested"
)

// User roles. Admins manage users, configuration and the audit log.
const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// Account statuses.
const (
	AccountFound     = "found"     // discovered by a scan, not yet reviewed
	AccountConfirmed = "confirmed" // reviewed and belongs to the person
	AccountRejected  = "rejected"  // reviewed and does not belong (kept so rescans skip it)
)

// StringList is stored as a JSON array.
type StringList []string

func (l StringList) Value() (driver.Value, error) {
	if l == nil {
		l = StringList{}
	}
	b, err := json.Marshal([]string(l))
	return string(b), err
}

func (l *StringList) Scan(src any) error {
	return scanJSON(src, l)
}

// JSONMap is stored as a JSON object.
type JSONMap map[string]any

func (m JSONMap) Value() (driver.Value, error) {
	if m == nil {
		m = JSONMap{}
	}
	b, err := json.Marshal(map[string]any(m))
	return string(b), err
}

func (m *JSONMap) Scan(src any) error {
	return scanJSON(src, m)
}

func scanJSON(src any, dst any) error {
	switch v := src.(type) {
	case string:
		return json.Unmarshal([]byte(v), dst)
	case []byte:
		return json.Unmarshal(v, dst)
	case nil:
		return nil
	default:
		return fmt.Errorf("unsupported JSON column type %T", src)
	}
}

// Person is a target (or sock puppet) in the database.
type Person struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	Aliases     StringList `json:"aliases"`
	Gender      string     `json:"gender"`
	Birthday    string     `json:"birthday"`
	Nationality string     `json:"nationality"`
	Ethnicity   string     `json:"ethnicity"`
	CivilStatus string     `json:"civil_status"`
	Religion    string     `json:"religion"`
	Summary     string     `json:"summary"`
	Notes       string     `json:"notes"`
	Tags        StringList `json:"tags"`
	AvatarID    string     `json:"avatar_id"`
	// BrowserProfile names the browser profile/container a sock puppet uses.
	BrowserProfile string `json:"browser_profile"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// PersonSummary is the light-weight view used by list endpoints, so lists
// never transfer images or full records (#574).
type PersonSummary struct {
	ID           string     `json:"id"`
	Kind         string     `json:"kind"`
	Name         string     `json:"name"`
	Aliases      StringList `json:"aliases"`
	Tags         StringList `json:"tags"`
	AvatarID     string     `json:"avatar_id"`
	Summary      string     `json:"summary"`
	ItemCount    int        `json:"item_count"`
	AccountCount int        `json:"account_count"`
	UpdatedAt    string     `json:"updated_at"`
	// NoteMatch is the line of the notes a search found.
	NoteMatch string `json:"note_match,omitempty"`
}

// PersonDetail bundles a person with everything attached to it.
type PersonDetail struct {
	Person
	Items       []Item           `json:"items"`
	Accounts    []Account        `json:"accounts"`
	Relations   []RelationView   `json:"relations"`
	Memberships []MembershipView `json:"memberships"`
	Media       []MediaInfo      `json:"media"`
}

// Item is a typed fact about a person: an email, phone number, IP, job...
type Item struct {
	ID         string `json:"id"`
	PersonID   string `json:"person_id"`
	Kind       string `json:"kind"`
	Value      string `json:"value"`
	Label      string `json:"label"`
	StartDate  string `json:"start_date"`
	EndDate    string `json:"end_date"`
	Source     string `json:"source"`
	Confidence int    `json:"confidence"`
	// Status is "confirmed" or "suggested" (found by a transform, an
	// import or an AI client and not yet reviewed).
	Status    string  `json:"status"`
	Data      JSONMap `json:"data"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// Account is an online account attributed to a person.
type Account struct {
	ID          string  `json:"id"`
	PersonID    string  `json:"person_id"`
	Service     string  `json:"service"`
	Username    string  `json:"username"`
	URL         string  `json:"url"`
	Status      string  `json:"status"`
	DisplayName string  `json:"display_name"`
	Bio         string  `json:"bio"`
	AvatarURL   string  `json:"avatar_url"`
	Data        JSONMap `json:"data"`
	CreatedAt   string  `json:"created_at"`
	CheckedAt   string  `json:"checked_at"`
}

// AccountSnapshot records the state of an account at a point in time, giving
// a history of profile pictures and bios (#68).
type AccountSnapshot struct {
	ID          string  `json:"id"`
	AccountID   string  `json:"account_id"`
	DisplayName string  `json:"display_name"`
	Bio         string  `json:"bio"`
	AvatarURL   string  `json:"avatar_url"`
	Data        JSONMap `json:"data"`
	TakenAt     string  `json:"taken_at"`
	// AvatarID is the stored copy of the profile picture, "" when there is
	// none. AvatarSavedAt is when that copy was first downloaded.
	AvatarID      string `json:"avatar_id,omitempty"`
	AvatarSavedAt string `json:"avatar_saved_at,omitempty"`
}

// Relation links two people (e.g. partner, sibling, colleague).
type Relation struct {
	ID        string `json:"id"`
	PersonID  string `json:"person_id"`
	OtherID   string `json:"other_id"`
	Type      string `json:"type"`
	Note      string `json:"note"`
	CreatedAt string `json:"created_at"`
}

// RelationView is a relation seen from one person's side.
type RelationView struct {
	Relation
	OtherName string `json:"other_name"`
	// Outgoing is true when the viewing person is the relation's person_id.
	Outgoing bool `json:"outgoing"`
}

// Organization is a company, school, club, group... (#590)
type Organization struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	Website     string     `json:"website"`
	Location    string     `json:"location"`
	Description string     `json:"description"`
	Notes       string     `json:"notes"`
	Tags        StringList `json:"tags"`
	CreatedAt   string     `json:"created_at"`
	UpdatedAt   string     `json:"updated_at"`
	MemberCount int        `json:"member_count"`
}

// Membership links a person to an organization.
type Membership struct {
	ID        string `json:"id"`
	OrgID     string `json:"org_id"`
	PersonID  string `json:"person_id"`
	Role      string `json:"role"`
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	Note      string `json:"note"`
	CreatedAt string `json:"created_at"`
}

// MembershipView includes the names of both sides.
type MembershipView struct {
	Membership
	OrgName    string `json:"org_name"`
	PersonName string `json:"person_name"`
}

// MediaInfo describes a stored image without its bytes.
type MediaInfo struct {
	ID        string `json:"id"`
	PersonID  string `json:"person_id"`
	Mime      string `json:"mime"`
	Size      int    `json:"size"`
	SHA256    string `json:"sha256"`
	Caption   string `json:"caption"`
	Source    string `json:"source"`
	CreatedAt string `json:"created_at"`
	// Meta holds EXIF data and other extracted metadata.
	Meta JSONMap `json:"meta"`
	// PHash is a perceptual hash used to find similar images.
	PHash string `json:"phash"`
	// Review is 'confirmed' (trusted as a face reference) or 'pending' (added
	// by automated discovery, awaiting a person's confirmation).
	Review string `json:"review"`
}

// User is a login account for the web interface (#616).
type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
	CreatedAt    string `json:"created_at"`
	// TwoFactor is set in user lists: two-factor login is on for the user.
	TwoFactor bool `json:"two_factor,omitempty"`
}
