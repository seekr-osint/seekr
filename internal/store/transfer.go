package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// DumpFormat identifies seekr export files.
const DumpFormat = "seekr-export"

// Dump is the full-database export format.
type Dump struct {
	Format        string         `json:"format"`
	Version       int            `json:"version"`
	ExportedAt    string         `json:"exported_at"`
	People        []Person       `json:"people"`
	Items         []Item         `json:"items"`
	Accounts      []Account      `json:"accounts"`
	Relations     []Relation     `json:"relations"`
	Organizations []Organization `json:"organizations"`
	Memberships   []Membership   `json:"memberships"`
	Media         []MediaDump    `json:"media"`
	AILog         []AILogEntry   `json:"ai_log"`
}

// MediaDump is an image including its bytes (base64 in JSON).
type MediaDump struct {
	MediaInfo
	Data []byte `json:"data"`
}

// Export dumps the whole database.
func (s *Store) Export(ctx context.Context) (Dump, error) {
	d := Dump{Format: DumpFormat, Version: 1, ExportedAt: now()}
	people, err := s.ListPeople(ctx, PeopleFilter{})
	if err != nil {
		return d, err
	}
	for _, ps := range people {
		det, err := s.GetPersonDetail(ctx, ps.ID)
		if err != nil {
			return d, err
		}
		d.People = append(d.People, det.Person)
		d.Items = append(d.Items, det.Items...)
		d.Accounts = append(d.Accounts, det.Accounts...)
		log, err := s.ListAILog(ctx, ps.ID)
		if err != nil {
			return d, err
		}
		d.AILog = append(d.AILog, log...)
		for _, m := range det.Media {
			info, data, err := s.GetMedia(ctx, m.ID)
			if err != nil {
				return d, err
			}
			d.Media = append(d.Media, MediaDump{MediaInfo: info, Data: data})
		}
	}
	if d.Relations, err = s.AllRelations(ctx); err != nil {
		return d, err
	}
	if d.Organizations, err = s.ListOrganizations(ctx, ""); err != nil {
		return d, err
	}
	ms, err := s.AllMemberships(ctx)
	if err != nil {
		return d, err
	}
	for _, m := range ms {
		d.Memberships = append(d.Memberships, m.Membership)
	}
	return d, nil
}

// ImportResult summarizes an import.
type ImportResult struct {
	People        int `json:"people"`
	Skipped       int `json:"skipped"`
	Organizations int `json:"organizations"`
}

// Import loads a seekr export or a legacy (pre-rewrite) seekr database
// export. Records whose ID already exists are skipped.
func (s *Store) Import(ctx context.Context, raw []byte) (ImportResult, error) {
	return s.ImportAs(ctx, raw, nil)
}

// ImportAs is Import for a user with the given access: relations and
// memberships of existing people they cannot see are left out.
func (s *Store) ImportAs(ctx context.Context, raw []byte, acc *Access) (ImportResult, error) {
	var probe struct {
		Format string `json:"format"`
	}
	_ = json.Unmarshal(raw, &probe)
	var d Dump
	if probe.Format == DumpFormat {
		if err := json.Unmarshal(raw, &d); err != nil {
			return ImportResult{}, fmt.Errorf("invalid export file: %w", err)
		}
	} else {
		var err error
		d, err = convertLegacy(raw)
		if err != nil {
			return ImportResult{}, err
		}
	}
	return s.importDump(ctx, d, acc)
}

func (s *Store) importDump(ctx context.Context, d Dump, acc *Access) (ImportResult, error) {
	var res ImportResult
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()

	exists := func(table, id string) bool {
		var x int
		return tx.QueryRowContext(ctx, `SELECT 1 FROM `+table+` WHERE id=?`, id).Scan(&x) == nil
	}
	// usable reports whether relations and memberships may refer to a person.
	usable := func(id string) bool { return acc.CanSeePerson(id) && exists("people", id) }
	imported := map[string]bool{}
	for i := range d.People {
		p := d.People[i]
		if p.ID != "" && exists("people", p.ID) {
			res.Skipped++
			continue
		}
		created, updated := p.CreatedAt, p.UpdatedAt
		// Exports of older versions have the AI log inside the notes.
		var oldLog []AILogEntry
		p.Notes, oldLog = splitAINotes(p.Notes, p.CreatedAt)
		if err := s.createPerson(ctx, tx, &p); err != nil {
			return res, err
		}
		if updated != "" {
			tx.ExecContext(ctx, `UPDATE people SET created_at=?, updated_at=? WHERE id=?`, created, updated, p.ID)
		}
		for j := range oldLog {
			oldLog[j].PersonID = p.ID
		}
		d.AILog = append(d.AILog, oldLog...)
		imported[p.ID] = true
		res.People++
	}
	for i := range d.Items {
		it := d.Items[i]
		if !imported[it.PersonID] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO items (`+itemCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			orNewID(it.ID), it.PersonID, it.Kind, it.Value, it.Label, it.StartDate, it.EndDate, it.Source,
			it.Confidence, itemStatus(it.Status), it.Data, orNow(it.CreatedAt), orNow(it.UpdatedAt)); err != nil {
			return res, err
		}
	}
	for i := range d.Accounts {
		a := d.Accounts[i]
		if !imported[a.PersonID] {
			continue
		}
		if a.Status == "" {
			a.Status = AccountFound
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO accounts (`+accountCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			orNewID(a.ID), a.PersonID, a.Service, a.Username, a.URL, a.Status, a.DisplayName, a.Bio, a.AvatarURL,
			a.Data, orNow(a.CreatedAt), orNow(a.CheckedAt)); err != nil {
			return res, err
		}
	}
	for i := range d.AILog {
		e := d.AILog[i]
		if !imported[e.PersonID] {
			continue
		}
		if err := s.createAILog(ctx, tx, &e); err != nil {
			return res, err
		}
	}
	for i := range d.Media {
		m := d.Media[i]
		if !imported[m.PersonID] || len(m.Data) == 0 {
			continue
		}
		if m.Mime == "" {
			m.Mime = http.DetectContentType(m.Data)
		}
		info := m.MediaInfo
		if err := s.createMedia(ctx, tx, &info, m.Data); err != nil {
			return res, err
		}
	}
	// A profile picture must be an image of the same person.
	for id := range imported {
		if _, err := tx.ExecContext(ctx, `UPDATE people SET avatar_id='' WHERE id=? AND avatar_id<>''
			AND NOT EXISTS (SELECT 1 FROM media WHERE media.id=people.avatar_id AND media.person_id=people.id)`, id); err != nil {
			return res, err
		}
	}
	for i := range d.Organizations {
		o := d.Organizations[i]
		if o.ID != "" && exists("organizations", o.ID) {
			continue
		}
		if err := s.createOrganization(ctx, tx, &o); err != nil {
			return res, err
		}
		res.Organizations++
	}
	for i := range d.Relations {
		r := d.Relations[i]
		if (!imported[r.PersonID] && !imported[r.OtherID]) || !usable(r.PersonID) || !usable(r.OtherID) {
			continue
		}
		r.ID = orNewID(r.ID)
		if exists("relations", r.ID) {
			continue
		}
		if err := s.createRelation(ctx, tx, &r); err != nil {
			return res, err
		}
	}
	for i := range d.Memberships {
		m := d.Memberships[i]
		if !usable(m.PersonID) || !exists("organizations", m.OrgID) {
			continue
		}
		m.ID = orNewID(m.ID)
		if exists("memberships", m.ID) {
			continue
		}
		if err := s.createMembership(ctx, tx, &m); err != nil {
			return res, err
		}
	}
	return res, tx.Commit()
}

func orNewID(id string) string {
	if id == "" {
		return NewID()
	}
	return id
}

func orNow(ts string) string {
	if ts == "" {
		return now()
	}
	return ts
}

// --- legacy import -------------------------------------------------------

type legacyPerson struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Gender         string `json:"gender"`
	Ethnicity      string `json:"ethnicity"`
	Maidenname     string `json:"maidenname"`
	Age            any    `json:"age"`
	Birthday       string `json:"bday"`
	Address        string `json:"address"`
	Civilstatus    string `json:"civilstatus"`
	Kids           string `json:"kids"`
	Occupation     string `json:"occupation"`
	Prevoccupation string `json:"prevoccupation"`
	Education      string `json:"education"`
	Military       string `json:"military"`
	Religion       string `json:"religion"`
	Pets           string `json:"pets"`
	Legal          string `json:"legal"`
	Political      string `json:"political"`
	Notes          string `json:"notes"`
	Pictures       map[string]struct {
		Img string `json:"img"`
	} `json:"pictures"`
	Phone map[string]struct {
		Number string `json:"number"`
	} `json:"phone"`
	Ips map[string]struct {
		IP string `json:"ip"`
	} `json:"ips"`
	Hobbies map[string]struct {
		Hobby string `json:"hobby"`
	} `json:"hobbies"`
	Clubs map[string]struct {
		Club string `json:"club"`
	} `json:"clubs"`
	Sources map[string]struct {
		URL string `json:"url"`
	} `json:"sources"`
	Email map[string]struct {
		Mail string `json:"mail"`
		Src  string `json:"src"`
	} `json:"email"`
	Accounts map[string]struct {
		InputData struct {
			User struct {
				Username string `json:"Username"`
			} `json:"user"`
			Service struct {
				Name   string `json:"name"`
				Domain string `json:"domain"`
			} `json:"service"`
		} `json:"input_data"`
		Info struct {
			URL string `json:"url"`
			Bio struct {
				Latest *struct {
					Data struct {
						Bio string `json:"bio"`
					} `json:"data"`
				} `json:"latest"`
			} `json:"bio"`
		} `json:"info"`
	} `json:"accounts"`
	Tags []struct {
		Name string `json:"name"`
	} `json:"tags"`
}

func convertLegacy(raw []byte) (Dump, error) {
	var people map[string]legacyPerson
	if err := json.Unmarshal(raw, &people); err != nil {
		return Dump{}, fmt.Errorf("file is neither a seekr export nor a legacy seekr database: %w", err)
	}
	if len(people) == 0 {
		return Dump{}, errors.New("no people found in legacy database")
	}
	d := Dump{Format: DumpFormat, Version: 1}
	ids := make([]string, 0, len(people))
	for id := range people {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, key := range ids {
		lp := people[key]
		if lp.Name == "" {
			continue
		}
		pid := NewID()
		p := Person{
			ID: pid, Kind: KindTarget, Name: lp.Name, Gender: lp.Gender, Ethnicity: lp.Ethnicity,
			Birthday: lp.Birthday, CivilStatus: lp.Civilstatus, Religion: lp.Religion, Notes: lp.Notes,
		}
		if lp.Maidenname != "" {
			p.Aliases = append(p.Aliases, lp.Maidenname)
		}
		for _, t := range lp.Tags {
			p.Tags = append(p.Tags, t.Name)
		}
		p.Tags = append(p.Tags, "imported")
		var extra []string
		for label, v := range map[string]string{"Kids": lp.Kids, "Military": lp.Military, "Pets": lp.Pets,
			"Legal": lp.Legal, "Political": lp.Political} {
			if strings.TrimSpace(v) != "" {
				extra = append(extra, label+": "+v)
			}
		}
		if age := fmt.Sprint(lp.Age); lp.Age != nil && age != "0" && age != "" {
			extra = append(extra, "Age (at time of entry): "+age)
		}
		sort.Strings(extra)
		if len(extra) > 0 {
			if p.Notes != "" {
				p.Notes += "\n\n"
			}
			p.Notes += strings.Join(extra, "\n")
		}
		d.People = append(d.People, p)

		add := func(kind, value, label, source string) {
			if strings.TrimSpace(value) == "" {
				return
			}
			d.Items = append(d.Items, Item{PersonID: pid, Kind: kind, Value: value, Label: label, Source: source, Data: JSONMap{}})
		}
		add("address", lp.Address, "", "")
		add("occupation", lp.Occupation, "current", "")
		add("occupation", lp.Prevoccupation, "previous", "")
		add("education", lp.Education, "", "")
		for _, v := range lp.Phone {
			add("phone", v.Number, "", "")
		}
		for _, v := range lp.Ips {
			add("ip", v.IP, "", "")
		}
		for _, v := range lp.Hobbies {
			add("hobby", v.Hobby, "", "")
		}
		for _, v := range lp.Clubs {
			add("club", v.Club, "", "")
		}
		for _, v := range lp.Sources {
			add("website", v.URL, "source", "")
		}
		for _, v := range lp.Email {
			add("email", v.Mail, "", v.Src)
		}
		for _, a := range lp.Accounts {
			acc := Account{
				PersonID: pid, Service: a.InputData.Service.Name, Username: a.InputData.User.Username,
				URL: a.Info.URL, Status: AccountConfirmed, Data: JSONMap{},
			}
			if a.Info.Bio.Latest != nil {
				acc.Bio = a.Info.Bio.Latest.Data.Bio
			}
			if acc.Service != "" && acc.Username != "" {
				d.Accounts = append(d.Accounts, acc)
			}
		}
		for _, pic := range lp.Pictures {
			b64 := pic.Img
			if i := strings.Index(b64, ","); strings.HasPrefix(b64, "data:") && i > 0 {
				b64 = b64[i+1:]
			}
			data, err := base64.StdEncoding.DecodeString(b64)
			if err != nil || len(data) == 0 {
				continue
			}
			d.Media = append(d.Media, MediaDump{
				MediaInfo: MediaInfo{PersonID: pid, Mime: http.DetectContentType(data), Source: "legacy import"},
				Data:      data,
			})
		}
	}
	d.ExportedAt = time.Now().UTC().Format(time.RFC3339)
	return d, nil
}

func itemStatus(s string) string {
	if s == ItemSuggested {
		return ItemSuggested
	}
	return ItemConfirmed
}
