package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
)

// factor is an account with a second factor and what a test needs to use it.
type factor struct {
	user     *domain.User
	key      []byte
	recovery []string
	session  string
	now      time.Time
}

// codeAt is the code offset time steps after the setup's.
func (e *factor) codeAt(offset int64) string {
	return domain.TOTPCode(e.key, domain.TOTPStep(e.now)+offset)
}

// after is the time offset steps after the setup.
func (e *factor) after(offset int64) time.Time {
	return e.now.Add(time.Duration(offset) * 30 * time.Second)
}

func (f *fixture) sessionOf(t *testing.T, user *domain.User, now time.Time) string {
	t.Helper()
	id, err := domain.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.Sessions.CreateSession(context.Background(), domain.Session{ID: id, UserID: user.ID, WorkspaceID: user.WorkspaceID,
		CreatedAt: now, ExpiresAt: now.Add(48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	return id
}

func recoveryHashes(t *testing.T) (codes, hashes []string) {
	t.Helper()
	codes, err := domain.NewRecoveryCodes()
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range codes {
		hashes = append(hashes, domain.ParseSecondFactorCode(code).RecoveryHash)
	}
	return codes, hashes
}

func (f *fixture) withFactor(t *testing.T, name string, role domain.Role) *factor {
	t.Helper()
	ctx := context.Background()
	user := f.member(t, name, role)
	e := &factor{user: user, now: time.Now().UTC().Truncate(30 * time.Second)}
	e.session = f.sessionOf(t, user, e.now)
	var err error
	if e.key, err = domain.NewTOTPKey(); err != nil {
		t.Fatal(err)
	}
	codes, hashes := recoveryHashes(t)
	e.recovery = codes
	if err := f.stores.SecondFactors.StartSecondFactor(ctx, domain.PendingSecondFactor{UserID: user.ID, WorkspaceID: user.WorkspaceID,
		SessionID: e.session, Key: e.key, ExpiresAt: e.now.Add(domain.SecondFactorSetupTTL)}, e.now); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.SecondFactors.ConfirmSecondFactor(ctx, user.ID, e.session, e.codeAt(0), hashes, e.now); err != nil {
		t.Fatal(err)
	}
	return e
}

func (f *fixture) sessionWorks(e *domain.User, session string, now time.Time) bool {
	_, err := f.stores.Sessions.GetSessionRole(context.Background(), session, e.ID, e.WorkspaceID, now)
	return err == nil
}

func testSecondFactorSetup(t *testing.T, f *fixture) {
	ctx, factors := context.Background(), f.stores.SecondFactors
	user := f.member(t, "factor-setup", domain.RoleOwner)
	now := time.Now().UTC().Truncate(30 * time.Second)
	mine, other := f.sessionOf(t, user, now), f.sessionOf(t, user, now)
	key, _ := domain.NewTOTPKey()
	_, hashes := recoveryHashes(t)
	start := func(session string, key []byte, replaces bool) {
		t.Helper()
		if err := factors.StartSecondFactor(ctx, domain.PendingSecondFactor{UserID: user.ID, WorkspaceID: user.WorkspaceID, SessionID: session,
			Key: key, Replaces: replaces, ExpiresAt: now.Add(domain.SecondFactorSetupTTL)}, now); err != nil {
			t.Fatal(err)
		}
	}
	code := domain.TOTPCode(key, domain.TOTPStep(now))
	if err := factors.ConfirmSecondFactor(ctx, user.ID, mine, code, hashes, now); !errors.Is(err, domain.ErrSecondFactorSetupExpired) {
		t.Fatalf("confirm without a setup = %v", err)
	}
	start(mine, key, false)
	if state, err := factors.GetSecondFactor(ctx, user.ID, now); err != nil || state.Enabled {
		t.Fatalf("a setup that waits counts as a second factor: %+v, %v", state, err)
	}
	for name, tc := range map[string]struct {
		session, code string
		at            time.Time
		want          error
	}{
		"another session": {other, code, now, domain.ErrSecondFactorSetupExpired},
		"wrong code":      {mine, domain.TOTPCode(key, domain.TOTPStep(now)+5), now, domain.ErrWrongCode},
		"too late":        {mine, domain.TOTPCode(key, domain.TOTPStep(now)+20), now.Add(domain.SecondFactorSetupTTL), domain.ErrSecondFactorSetupExpired},
	} {
		if err := factors.ConfirmSecondFactor(ctx, user.ID, tc.session, tc.code, hashes, tc.at); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if err := factors.ConfirmSecondFactor(ctx, user.ID, mine, code, hashes, now); err != nil {
		t.Fatal(err)
	}
	if f.sessionWorks(user, other, now) || !f.sessionWorks(user, mine, now) {
		t.Error("a setup must end the other sessions and keep its own")
	}
	state, err := factors.GetSecondFactor(ctx, user.ID, now)
	if err != nil || !state.Enabled || state.RecoveryCodesLeft != domain.RecoveryCodeCount || state.Since == nil || !state.Since.Equal(now) {
		t.Errorf("state = %+v, %v", state, err)
	}
	// The code of the setup is used up.
	if _, err := factors.UseCode(ctx, user.ID, code, now); !errors.Is(err, domain.ErrWrongCode) {
		t.Errorf("the setup's code again = %v", err)
	}

	// A setup that no code of the current factor allowed does not replace it.
	second, _ := domain.NewTOTPKey()
	next := domain.TOTPCode(second, domain.TOTPStep(now))
	start(mine, second, false)
	if err := factors.ConfirmSecondFactor(ctx, user.ID, mine, next, hashes, now); !errors.Is(err, domain.ErrSecondFactorSetupExpired) {
		t.Fatalf("replaced without a code: %v", err)
	}
	start(mine, second, true)
	_, newHashes := recoveryHashes(t)
	if err := factors.ConfirmSecondFactor(ctx, user.ID, mine, next, newHashes, now); err != nil {
		t.Fatal(err)
	}
	if _, err := factors.UseCode(ctx, user.ID, domain.TOTPCode(key, domain.TOTPStep(now)+1), now); !errors.Is(err, domain.ErrWrongCode) {
		t.Errorf("a code of the replaced key = %v", err)
	}
	if _, err := factors.UseRecoveryCode(ctx, user.ID, hashes[0], domain.SecondFactorForRemove, now); !errors.Is(err, domain.ErrWrongCode) {
		t.Errorf("a recovery code of the replaced factor = %v", err)
	}
	if f.auditCount(t, domain.AuditSecondFactorSet) != 2 {
		t.Error("each setup must be audited once")
	}
	// Neither the key nor a code is anywhere in the database.
	var stored string
	if err := f.stores.DB.QueryRowContext(ctx, f.pick(`SELECT key_sealed FROM second_factors WHERE user_id = ?`,
		`SELECT key_sealed FROM second_factors WHERE user_id = $1`), user.ID).Scan(&stored); err != nil ||
		!strings.HasPrefix(stored, `{"v":2,"k":`) || strings.Contains(stored, domain.TOTPKeyText(second)) || strings.Contains(stored, string(second)) {
		t.Errorf("stored key = %.40s, %v; want it sealed", stored, err)
	}
}

func testSecondFactorCodes(t *testing.T, f *fixture) {
	ctx, factors := context.Background(), f.stores.SecondFactors
	e := f.withFactor(t, "factor-codes", domain.RoleOwner)
	use := func(code string, at time.Time) error {
		_, err := factors.UseCode(ctx, e.user.ID, code, at)
		return err
	}
	if err := use(e.codeAt(1), e.after(0)); err != nil {
		t.Fatalf("the code after = %v", err)
	}
	if err := use(e.codeAt(1), e.after(1)); !errors.Is(err, domain.ErrWrongCode) {
		t.Fatalf("the same code again = %v", err)
	}
	if err := use(e.codeAt(3), e.after(3)); err != nil {
		t.Fatal(err)
	}
	if err := use(e.codeAt(2), e.after(3)); !errors.Is(err, domain.ErrWrongCode) {
		t.Fatalf("an older code than the last one used = %v", err)
	}
	if err := use(e.codeAt(4), e.after(5)); err != nil {
		t.Fatalf("the code before = %v", err)
	}
	if _, err := factors.UseCode(ctx, e.user.ID+1000, "123456", e.now); !errors.Is(err, domain.ErrNoSecondFactor) {
		t.Fatalf("an account without one = %v", err)
	}

	// Sent at once from several replicas, a code works once.
	var wg sync.WaitGroup
	results := make([]error, 8)
	for i := range results {
		wg.Add(1)
		go func() { defer wg.Done(); results[i] = use(e.codeAt(10), e.after(10)) }()
	}
	wg.Wait()
	right := 0
	for _, err := range results {
		if err == nil {
			right++
		} else if !errors.Is(err, domain.ErrWrongCode) {
			t.Errorf("a code sent at once = %v", err)
		}
	}
	if right != 1 {
		t.Fatalf("a code sent %d times at once worked %d times", len(results), right)
	}

	// A sealed key belongs to its row.
	thief := f.withFactor(t, "factor-thief", domain.RoleOwner)
	if _, err := f.stores.DB.ExecContext(ctx, f.pick(`UPDATE second_factors SET key_sealed = (SELECT key_sealed FROM second_factors WHERE user_id = ?) WHERE user_id = ?`,
		`UPDATE second_factors SET key_sealed = (SELECT key_sealed FROM second_factors WHERE user_id = $1) WHERE user_id = $2`), thief.user.ID, e.user.ID); err != nil {
		t.Fatal(err)
	}
	if err := use(domain.TOTPCode(thief.key, domain.TOTPStep(thief.now)+20), thief.after(20)); err == nil || errors.Is(err, domain.ErrWrongCode) {
		t.Fatalf("a key copied from another account = %v, want it refused as damaged", err)
	}
}

func testSecondFactorWrongCodes(t *testing.T, f *fixture) {
	ctx, factors := context.Background(), f.stores.SecondFactors
	e := f.withFactor(t, "factor-wrong", domain.RoleOwner)
	wrong := e.codeAt(-1000)
	// All at once: the limit holds however they are sent.
	var wg sync.WaitGroup
	var mu sync.Mutex
	stops, refused := 0, 0
	for range domain.MaxWrongCodes + 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stopped, err := factors.UseCode(ctx, e.user.ID, wrong, e.now)
			mu.Lock()
			defer mu.Unlock()
			if stopped {
				stops++
			}
			if errors.Is(err, domain.ErrCodesStopped) {
				refused++
			}
		}()
	}
	wg.Wait()
	if stops != 1 || refused != 5 || f.auditCount(t, domain.AuditCodesStopped) != 1 {
		t.Fatalf("stopped %d times, refused %d, audited %d; want 1, 5, 1", stops, refused, f.auditCount(t, domain.AuditCodesStopped))
	}
	var stopped *domain.CodesStoppedError
	if _, err := factors.UseCode(ctx, e.user.ID, e.codeAt(4), e.after(4)); !errors.As(err, &stopped) || stopped.RetryAfter > domain.WrongCodeWindow || stopped.RetryAfter < 23*time.Hour {
		t.Fatalf("a right code while stopped = %v", err)
	}
	if state, err := factors.GetSecondFactor(ctx, e.user.ID, e.after(4)); err != nil || state.CodesStoppedUntil == nil {
		t.Fatalf("state while stopped = %+v, %v", state, err)
	}
	// Recovery codes still work, each once.
	hash := domain.ParseSecondFactorCode(e.recovery[0]).RecoveryHash
	if left, err := factors.UseRecoveryCode(ctx, e.user.ID, hash, domain.SecondFactorForRemove, e.now); err != nil || left != domain.RecoveryCodeCount-1 {
		t.Fatalf("recovery code while stopped = %d, %v", left, err)
	}
	if _, err := factors.UseRecoveryCode(ctx, e.user.ID, hash, domain.SecondFactorForRemove, e.now); !errors.Is(err, domain.ErrWrongCode) {
		t.Fatalf("a recovery code twice = %v", err)
	}
	other := f.withFactor(t, "factor-other", domain.RoleOwner)
	if _, err := factors.UseRecoveryCode(ctx, other.user.ID, domain.ParseSecondFactorCode(e.recovery[1]).RecoveryHash, domain.SecondFactorForRemove, e.now); !errors.Is(err, domain.ErrWrongCode) {
		t.Fatalf("somebody else's recovery code = %v", err)
	}
	// After the window codes work again, and the count starts anew.
	day := int64(domain.WrongCodeWindow / (30 * time.Second))
	if _, err := factors.UseCode(ctx, e.user.ID, e.codeAt(day), e.after(day)); err != nil {
		t.Fatalf("a code after the window = %v", err)
	}
	if stopped, err := factors.UseCode(ctx, e.user.ID, wrong, e.after(day)); stopped || !errors.Is(err, domain.ErrWrongCode) {
		t.Fatalf("the first wrong code of a new window = %v, %v", stopped, err)
	}
	// No code, key or recovery code is in the audit trail.
	events, err := f.stores.Audit.ListAuditEvents(ctx, e.user.WorkspaceID, domain.AuditFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprintf("%+v", events)
	for _, secret := range []string{wrong, e.recovery[0], strings.ReplaceAll(e.recovery[0], "-", ""), hash, domain.TOTPKeyText(e.key)} {
		if strings.Contains(text, secret) {
			t.Errorf("the audit trail holds %q", secret)
		}
	}
}

func testSecondFactorRemoval(t *testing.T, f *fixture) {
	ctx, factors := context.Background(), f.stores.SecondFactors
	e := f.withFactor(t, "factor-remove", domain.RoleOwner)
	remove := func(workspace domain.WorkspaceID, user int, end bool) error {
		return factors.RemoveSecondFactor(ctx, domain.SecondFactorRemoval{WorkspaceID: workspace, UserID: user,
			By: domain.SecondFactorRemovedByOwner, EndSessions: end}, e.now)
	}
	elsewhere := f.newWorkspace(t, "factor-elsewhere")
	if err := remove(elsewhere, e.user.ID, true); !errors.Is(err, domain.ErrNoSecondFactor) || !f.sessionWorks(e.user, e.session, e.now) {
		t.Fatalf("removal from another workspace = %v", err)
	}
	if err := remove(e.user.WorkspaceID, e.user.ID, true); err != nil {
		t.Fatal(err)
	}
	if f.sessionWorks(e.user, e.session, e.now) {
		t.Error("the sessions must end")
	}
	if err := remove(e.user.WorkspaceID, e.user.ID, true); !errors.Is(err, domain.ErrNoSecondFactor) {
		t.Errorf("a second removal = %v", err)
	}
	if n := f.auditCount(t, domain.AuditSecondFactorRemoved); n != 1 {
		t.Errorf("removals audited = %d", n)
	}

	// The list says who has one; it goes with the membership, but not when the
	// member is the last owner and stays.
	listed := func(id int) bool {
		members, err := f.stores.Users.ListWorkspaceMembers(ctx, e.user.WorkspaceID)
		if err != nil {
			t.Fatal(err)
		}
		for _, member := range members {
			if member.UserID == id {
				return member.SecondFactor
			}
		}
		return false
	}
	gone := f.withFactor(t, "factor-gone", domain.RoleOperator)
	if !listed(gone.user.ID) || listed(e.user.ID) {
		t.Error("the member list does not say who has a second factor")
	}
	if err := f.stores.Users.RemoveWorkspaceMember(ctx, gone.user.WorkspaceID, gone.user.ID); err != nil {
		t.Fatal(err)
	}
	if state, err := factors.GetSecondFactor(ctx, gone.user.ID, e.now); err != nil || state.Enabled || state.RecoveryCodesLeft != 0 {
		t.Errorf("a removed member keeps a second factor: %+v, %v", state, err)
	}
}

// A key rotation covers the keys of second factors, also one that waits.
func testSecondFactorRotation(t *testing.T, f *fixture) {
	ctx := context.Background()
	e := f.withFactor(t, "factor-rotation", domain.RoleOwner)
	waiting := f.member(t, "factor-waiting", domain.RoleOwner)
	session := f.sessionOf(t, waiting, e.now)
	key, _ := domain.NewTOTPKey()
	if err := f.stores.SecondFactors.StartSecondFactor(ctx, domain.PendingSecondFactor{UserID: waiting.ID, WorkspaceID: waiting.WorkspaceID,
		SessionID: session, Key: key, ExpiresAt: e.now.Add(time.Hour)}, e.now); err != nil {
		t.Fatal(err)
	}
	const newSecret = "rotated-test-secret-with-more-than-thirty-two-bytes"
	open := func(previous map[string]string) *store.Stores {
		keys, err := secrets.NewLocalProvider("v2", newSecret, previous)
		if err != nil {
			t.Fatal(err)
		}
		cfg := f.cfg
		cfg.EncryptionSecret, cfg.Keys = newSecret, keys
		stores, err := store.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stores.Close() })
		return stores
	}
	rotating := open(map[string]string{"bootstrap-v1": testEncryptionSecret})
	if n, remaining, err := rotating.Operations.RewrapOperationData(ctx, "bootstrap-v1", 10); err != nil || n != 2 || remaining != 0 {
		t.Fatalf("rewrap = %d, %d left, %v; want both keys", n, remaining, err)
	}
	rotated := open(nil)
	if _, err := rotated.SecondFactors.UseCode(ctx, e.user.ID, e.codeAt(2), e.after(2)); err != nil {
		t.Errorf("a code after the rotation = %v", err)
	}
	_, hashes := recoveryHashes(t)
	if err := rotated.SecondFactors.ConfirmSecondFactor(ctx, waiting.ID, session, domain.TOTPCode(key, domain.TOTPStep(e.now)), hashes, e.now); err != nil {
		t.Errorf("a setup that waited through the rotation = %v", err)
	}
}
