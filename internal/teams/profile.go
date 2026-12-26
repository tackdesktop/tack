package teams

import (
	"context"
	"log"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// The full profile: what the company's directory says of a person.

var _ demo.Profiles = (*Bridge)(nil)

var graphPerson = regexp.MustCompile(`^/v1\.0/users/[0-9a-fA-F-]{36}(/manager|/directReports)?$`)

type graphUser struct {
	ID         string   `json:"id"`
	Name       string   `json:"displayName"`
	Title      string   `json:"jobTitle"`
	Department string   `json:"department"`
	Company    string   `json:"companyName"`
	Office     string   `json:"officeLocation"`
	Mail       string   `json:"mail"`
	UPN        string   `json:"userPrincipalName"`
	Phones     []string `json:"businessPhones"`
	Mobile     string   `json:"mobilePhone"`
}

type profileSlot struct {
	at     time.Time
	fields []demo.ProfileField
}

// Profile is a person's fields, kept for an hour.
func (b *Bridge) Profile(user string) []demo.ProfileField {
	u, ok := b.person(user)
	oid, work := strings.CutPrefix(u.MRI, "8:orgid:")
	if !ok || b.remote == nil {
		return nil
	}
	mail := demo.ProfileField{Section: "CONTACT", Key: "email", Label: "Email Address", Text: u.Email}
	if !work {
		return []demo.ProfileField{mail}
	}
	b.mu.Lock()
	kept := b.profiles[user]
	b.mu.Unlock()
	if time.Since(kept.at) < time.Hour {
		return kept.fields
	}
	ctx, cancel := context.WithTimeout(b.ctx, 20*time.Second)
	defer cancel()
	var p, boss graphUser
	var reports struct{ Value []graphUser }
	var all sync.WaitGroup
	get := func(rest string, out any) (err error) {
		return b.remote.do(ctx, "perfil", "GET", audGraph, graph+"/users/"+url.PathEscape(oid)+rest, nil, out)
	}
	all.Add(2)
	go func() { defer all.Done(); _ = get("/manager?$select=id,displayName,jobTitle", &boss) }() // 404: nobody's above
	go func() { defer all.Done(); _ = get("/directReports?$select=id,displayName,jobTitle", &reports) }()
	err := get("?$select=id,displayName,jobTitle,department,companyName,officeLocation,mail,userPrincipalName,businessPhones,mobilePhone", &p)
	all.Wait()
	if err != nil {
		log.Printf("teams: %v", err)
		return []demo.ProfileField{mail}
	}
	var mris []string
	for _, g := range append([]graphUser{boss}, reports.Value...) {
		if g.ID != "" && len(mris) < 30 {
			mris = append(mris, "8:orgid:"+g.ID)
		}
	}
	b.introduce(mris)
	person := func(g graphUser) []string {
		if g.ID == "" {
			return nil
		}
		return []string{b.userID("8:orgid:" + g.ID)}
	}
	var team []string
	for _, g := range reports.Value {
		if len(team) < 29 {
			team = append(team, person(g)...)
		}
	}
	if mail.Text == "" {
		if mail.Text = p.Mail; mail.Text == "" {
			mail.Text = p.UPN
		}
	}
	const contact, people, about = "CONTACT", "PEOPLE", "ADDITIONAL_INFO"
	fields := []demo.ProfileField{mail,
		{Section: contact, Key: "mobile", Label: "Mobile", Text: p.Mobile},
		{Section: contact, Key: "phone", Label: "Phone", Text: strings.Join(p.Phones, ", ")},
		{Section: people, Key: "manager", Label: "Manager", People: person(boss)},
		{Section: people, Key: "reports", Label: "Direct reports", People: team},
		{Section: about, Key: "title", Label: "Title", Text: p.Title},
		{Section: about, Key: "department", Label: "Department", Text: p.Department},
		{Section: about, Key: "office", Label: "Office", Text: p.Office},
		{Section: about, Key: "company", Label: "Company", Text: p.Company}}
	b.mu.Lock()
	b.profiles[user] = profileSlot{time.Now(), fields}
	b.mu.Unlock()
	return fields
}
