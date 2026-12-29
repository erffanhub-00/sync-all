package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/erffanhub-00/sync-all/internal/gitx"
)

// Credential is the stored GitHub sign-in, held in memory only and zeroed
// as soon as the API work is done. It is never logged, saved, put in an
// argument or a URL.
type Credential struct {
	Username []byte
	Password []byte
}

func (c *Credential) Zero() {
	for i := range c.Username {
		c.Username[i] = 0
	}
	for i := range c.Password {
		c.Password[i] = 0
	}
}

// FillCredential asks git's credential helper (Git Credential Manager on
// Windows) for the stored github.com HTTPS credential, over pipes.
func FillCredential(ctx context.Context, git *gitx.Runner) (*Credential, error) {
	out, err := git.Run(ctx, gitx.Options{
		Timeout: 30 * time.Second,
		Stdin:   []byte("protocol=https\nhost=github.com\n\n"),
	}, "credential", "fill")
	if err != nil {
		return nil, fmt.Errorf("no saved GitHub sign-in was found on this computer (%s). Sign in once with git (for example by cloning a private repository), then scan again", err)
	}
	cred := &Credential{}
	for _, line := range strings.Split(out, "\n") {
		k, v, found := strings.Cut(strings.TrimRight(line, "\r"), "=")
		if !found {
			continue
		}
		switch k {
		case "username":
			cred.Username = []byte(v)
		case "password":
			cred.Password = []byte(v)
		}
	}
	if len(cred.Password) == 0 {
		cred.Zero()
		return nil, fmt.Errorf("the saved GitHub sign-in is incomplete. Sign in again with git, then scan again")
	}
	return cred, nil
}

// GitHub is a minimal API client: who am I, and which repos do I own.
type GitHub struct {
	Base  string // https://api.github.com
	HTTP  *http.Client
	Token []byte // borrowed from Credential; not owned, not copied to disk
}

func NewGitHub(cred *Credential) *GitHub {
	return &GitHub{
		Base:  "https://api.github.com",
		HTTP:  &http.Client{Timeout: 15 * time.Second},
		Token: cred.Password,
	}
}

type apiRepo struct {
	Name          string `json:"name"`
	Private       bool   `json:"private"`
	Fork          bool   `json:"fork"`
	Archived      bool   `json:"archived"`
	Disabled      bool   `json:"disabled"`
	Size          int64  `json:"size"`
	DefaultBranch string `json:"default_branch"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (g *GitHub) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.Base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+string(g.Token))
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := g.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub could not be reached — this looks like a network problem. Check your internet connection, then scan again")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("GitHub rejected the saved sign-in (it may have expired). Sign in again with git, then scan again")
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			reset := resp.Header.Get("X-RateLimit-Reset")
			if ts, err := strconv.ParseInt(reset, 10, 64); err == nil {
				return fmt.Errorf("GitHub asked sync-all to slow down (rate limit). Nothing is wrong with your account; try again after %s",
					time.Unix(ts, 0).Format("15:04"))
			}
			return fmt.Errorf("GitHub asked sync-all to slow down (rate limit). Nothing is wrong with your account; wait a few minutes, then scan again")
		}
		return fmt.Errorf("GitHub refused the request (HTTP %d). Your sign-in may not have permission for this; check it on GitHub, then scan again", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("GitHub returned an error (HTTP %d). This is usually temporary; wait a moment, then scan again", resp.StatusCode)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("GitHub sent a response sync-all could not read. Nothing was changed; scan again, and if it keeps happening, check githubstatus.com")
	}
	return nil
}

// Account returns the login the credential belongs to.
func (g *GitHub) Account(ctx context.Context) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	if err := g.get(ctx, "/user", &user); err != nil {
		return "", err
	}
	if user.Login == "" {
		return "", fmt.Errorf("GitHub did not say which account this sign-in belongs to, so sync-all stopped rather than guess. Sign in again with git, then scan again")
	}
	return user.Login, nil
}

// OwnedRepos lists every repository the account owns, public and
// private, following pagination to the end.
func (g *GitHub) OwnedRepos(ctx context.Context) ([]*GHRepo, error) {
	var out []*GHRepo
	for page := 1; ; page++ {
		var batch []apiRepo
		path := fmt.Sprintf("/user/repos?affiliation=owner&per_page=100&page=%d", page)
		if err := g.get(ctx, path, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			out = append(out, &GHRepo{
				Name: r.Name, Owner: r.Owner.Login, Private: r.Private,
				Fork: r.Fork, Archived: r.Archived, Disabled: r.Disabled,
				SizeKB: r.Size, DefaultBranch: r.DefaultBranch,
			})
		}
		if len(batch) < 100 {
			return out, nil
		}
	}
}
