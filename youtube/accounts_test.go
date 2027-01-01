package youtube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/elianiva/meiro/internal/tear"
)

func TestAccountChannelsReadIdentityTokensAndDeduplicate(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		defaultIndex, n := tear.IntRange(0, 5).Draw(t, "default"), tear.IntRange(0, 5).Draw(t, "accounts")
		accounts, want, seen := []string{}, []AccountChannel{}, map[[4]string]bool{}
		for range n {
			name, mode, suffix := tear.SampledFrom([]string{"Main", "Brand", "Same", ""}).Draw(t, "name"), tear.SampledFrom([]string{"valid", "malformed", "none"}).Draw(t, "mode"), tear.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "id")
			index, pageID := tear.IntRange(0, 42).Draw(t, "index"), ""
			if tear.Bool().Draw(t, "page") {
				pageID = "UC" + suffix
			}
			var tokens []string
			if mode == "valid" {
				style := map[string]string{"rel": "/signin?authuser=%d", "abs": "https://www.youtube.com/signin?next=%%2F&authuser=%d", "proto": "//www.youtube.com/signin?authuser=%d"}[tear.SampledFrom([]string{"rel", "abs", "proto"}).Draw(t, "style")]
				tokens = append(tokens, fmt.Sprintf(`{"accountSigninToken":{"signinUrl":%q}}`, fmt.Sprintf(style, index)))
			}
			if mode == "malformed" {
				badURL := tear.SampledFrom([]string{"", "/signin?next=%2F", "/signin?authuser=", "/signin?authuser=-1", "/signin?authuser=%2B1", "/signin?authuser=person@example.com", "/signin?authuser=1&authuser=2", "/signin?authuser=1&next=%zz", "/signin?authuser=999999999999999999999999999999", "https://[invalid/signin?authuser=2", "/signin?authuser=" + tear.StringMatching(`[A-Za-z@+_-]{1,6}`).Draw(t, "bad")}).Draw(t, "badUrl")
				tokens = append(tokens, fmt.Sprintf(`{"accountSigninToken":{"signinUrl":%q}}`, badURL))
			}
			if pageID != "" {
				tokens = append(tokens, fmt.Sprintf(`{"pageIdToken":{"pageId":%q}}`, pageID))
			}
			service := ""
			if len(tokens) > 0 {
				service = fmt.Sprintf(`,"serviceEndpoint":{"selectActiveIdentityEndpoint":{"supportedTokens":[%s]}}`, strings.Join(tokens, ","))
			}
			key := "accountItem"
			if tear.Bool().Draw(t, "renderer") {
				key = "accountItemRenderer"
			}
			accounts = append(accounts, fmt.Sprintf(`{%q:{"accountName":{"simpleText":%q},"hasChannel":true%s}}`, key, name, service))
			expectedIndex := map[string]int{"valid": index, "malformed": -1, "none": defaultIndex}[mode]
			if name == "" && pageID == "" {
				continue
			}
			identity := [4]string{strconv.Itoa(expectedIndex), pageID, name, ""}
			if seen[identity] {
				continue
			}
			seen[identity] = true
			want = append(want, AccountChannel{AccountIndex: expectedIndex, Name: name, ChannelID: pageID, Disabled: expectedIndex < 0})
		}
		page := fmt.Sprintf(`{"contents":[%s]}`, strings.Join(accounts, ","))
		got := extractAccountChannels(decodeResponse([]byte(page)), defaultIndex)
		if !slices.Equal(got, want) {
			t.Fatalf("accounts = %+v, want %+v\n%s", got, want, page)
		}
	})
}

func TestSignInAccountsUseTheWebSwitcher(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		accountIndex := tear.IntRange(0, 5).Draw(t, "accountIndex")
		suffix := tear.StringMatching(`[A-Za-z0-9]{1,5}`).Draw(t, "suffix")
		mode := tear.SampledFrom([]string{"valid", "xssi", "html", "unsafeHost", "unsafeScheme"}).Draw(t, "mode")
		n := tear.IntRange(0, 3).Draw(t, "accounts")
		var sections, wantName, wantEmail []string
		var wantIndexes []int
		for i := range n {
			name, email := fmt.Sprintf("Name%d%s", i, suffix), fmt.Sprintf("user%d%s@example.test", i, suffix)
			idx := tear.IntRange(0, 9).Draw(t, "idx")
			sections = append(sections, fmt.Sprintf(`{"accountSectionListRenderer":{"header":{"googleAccountHeaderRenderer":{"email":{"simpleText":%q}}},"contents":[{"accountItemSectionRenderer":{"contents":[{"accountItem":{"accountName":{"simpleText":%q},"serviceEndpoint":{"selectActiveIdentityEndpoint":{"supportedTokens":[{"accountSigninToken":{"signinUrl":%q}}]}}}}]}}]}}`, email, name, fmt.Sprintf("/signin?authuser=%d", idx)))
			wantName, wantEmail, wantIndexes = append(wantName, name), append(wantEmail, email), append(wantIndexes, idx)
		}
		switcher := fmt.Sprintf(`{"data":{"actions":[{"getMultiPageMenuAction":{"menu":{"multiPageMenuRenderer":{"sections":[%s]}}}}]}}`, strings.Join(sections, ","))
		var calls int
		var method, callURL, cookie, authUser string
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{AccountIndex: accountIndex})
		base := map[string]string{"unsafeHost": "https://example.test", "unsafeScheme": "http://www.youtube.com"}[mode]
		client := NewClient(Options{BaseURL: base, CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			method, callURL, cookie, authUser = r.Method, r.URL.String(), r.Header.Get("Cookie"), r.Header.Get("X-Goog-AuthUser")
			body := map[string]string{"valid": switcher, "xssi": ")]}'\n" + switcher, "html": "<html>Sign in</html>"}[mode]
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}})
		list, err := client.GetSignInAccounts(context.Background())
		if mode == "unsafeHost" || mode == "unsafeScheme" {
			if err == nil || calls != 0 {
				t.Fatalf("unsafe base accepted: err=%v calls=%d", err, calls)
			}
			return
		}
		if calls != 1 || method != http.MethodGet || callURL != "https://www.youtube.com/getAccountSwitcherEndpoint" || cookie != "SAPISID=test" || authUser != strconv.Itoa(accountIndex) {
			t.Fatalf("calls=%d %s %s cookie=%q authUser=%q", calls, method, callURL, cookie, authUser)
		}
		if mode == "html" {
			if err == nil {
				t.Fatal("an HTML sign-in page was accepted")
			}
			return
		}
		if err != nil || len(list.Items) != len(wantName) {
			t.Fatalf("err=%v items=%+v want %d", err, list.Items, len(wantName))
		}
		for i, item := range list.Items {
			if item.Name != wantName[i] || item.Email != wantEmail[i] || item.AccountIndex != wantIndexes[i] || item.Disabled {
				t.Fatalf("item %d = %+v, want %q %q %d", i, item, wantName[i], wantEmail[i], wantIndexes[i])
			}
		}
	})
}

func TestGetAccountDetailsDoesNotReportUnauthorizedWhenSwitcherRejects(t *testing.T) {
	tear.Check(t, func(t *tear.T) {
		status := tear.SampledFrom([]int{http.StatusUnauthorized, http.StatusForbidden}).Draw(t, "status")
		name := tear.StringMatching(`[A-Za-z]{3,10}`).Draw(t, "name")
		auth, _ := NewCookieAuth("SAPISID=test", CookieOptions{})
		client := NewClient(Options{CookieAuth: auth, HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/account/account_menu") {
				body := fmt.Sprintf(`{"activeAccountHeaderRenderer":{"accountName":{"simpleText":%q}}}`, name)
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			}
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("denied")), Request: r}, nil
		})}})
		details, err := client.GetAccountDetails(context.Background())
		if err == nil || details != nil || errors.Is(err, ErrUnauthorized) {
			t.Fatalf("status=%d: details=%+v err=%v (isUnauthorized=%t)", status, details, err, errors.Is(err, ErrUnauthorized))
		}
	})
}
