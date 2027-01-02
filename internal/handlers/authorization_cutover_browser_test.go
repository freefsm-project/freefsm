package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/freefsm-project/freefsm/internal/authorization"
	"github.com/freefsm-project/freefsm/internal/config"
	"github.com/freefsm-project/freefsm/internal/ent"
	"github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/freefsm-project/freefsm/internal/services"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

// This restarts the HTTP stack and browser against the same upgraded schema.
// Process and service-manager restart certification is separate.
func TestReviewedAuthorizationCutoverRestartBrowser(t *testing.T) {
	if os.Getenv("BROWSER_TESTS") != "1" {
		t.Skip("set BROWSER_TESTS=1 and FREEFSM_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	pool, client, router, _, _, admin := permissionHTTPFixture(t, true)
	// Give both additional accounts the fixture password so that inactivity
	// alone accounts for the disabled user's login failure.
	var editor int64
	if err := pool.QueryRow(ctx, `UPDATE users SET password_hash=(SELECT password_hash FROM users WHERE id=$1)
		WHERE email='legacy@test' RETURNING id`, admin).Scan(&editor); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users(company_id,email,name,password_hash,role,is_active)
		SELECT company_id,'disabled@test','Disabled technician',password_hash,'tech',false FROM users WHERE id=$1`, admin); err != nil {
		t.Fatal(err)
	}

	before := runReviewedCutoverBrowser(t, router, "")
	checkReviewedCutoverEvidence(t, pool, admin, editor, before)
	cfg := pool.Config()
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	pool.Close()

	reopened, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	db := stdlib.OpenDB(*cfg.ConnConfig)
	fresh := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	defer fresh.Close()
	sessions := services.NewSessionService(reopened)
	restarted := middleware.Company(services.NewCompanySettingsService(fresh))(
		New(reopened, fresh, sessions, &config.Config{UploadDir: t.TempDir(), MaxUploadSize: 25 << 20}))
	after := runReviewedCutoverBrowser(t, restarted, before.OperationID)
	if after != before {
		t.Fatal("original Customer receipt changed after restart")
	}
	checkReviewedCutoverEvidence(t, reopened, admin, editor, after)
}

func checkReviewedCutoverEvidence(t *testing.T, pool *pgxpool.Pool, admin, editor int64, receipt authorization.WebReceipt) {
	t.Helper()
	ctx := context.Background()
	var intact bool
	err := pool.QueryRow(ctx, `SELECT
		(SELECT ready AND NOT fresh_install FROM authorization_state)
		AND (SELECT count(*)=3 FROM authorization_audit WHERE action='cutover.user.approve' AND actor_id=$1)
		AND (SELECT count(*)=1 FROM authorization_audit WHERE action='cutover.commit' AND actor_id=$1)
		AND (SELECT count(*)=1 AND min(id)=$3 FROM customers WHERE display_name='Reviewed browser customer')
		AND (SELECT count(*)=1 FROM web_action_receipts WHERE user_id=$2 AND operation_id=$4
			AND effect_id=$3 AND action='customer.save' AND disposition='saved')
		AND (SELECT count(*)=1 AND count(*) FILTER (WHERE actor_id=$2 AND role_id=2 AND channel='web'
			AND target_type='customer' AND target_id=$3 AND operation_id=$4 AND outcome='success')=1
			FROM authorization_audit WHERE action='customer.create')`,
		admin, editor, receipt.EffectID, receipt.OperationID).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("review, Customer effect, protected audit or receipt mismatch: %v", err)
	}
	for _, statement := range []string{
		`UPDATE authorization_audit SET detail='{}' WHERE action='customer.create'`,
		`DELETE FROM authorization_audit WHERE action='customer.create'`,
		`TRUNCATE authorization_audit`,
	} {
		// Roll back even if a missing guard unexpectedly permits the attempt.
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, denied := tx.Exec(ctx, statement)
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		var pgErr *pgconn.PgError
		if !errors.As(denied, &pgErr) || pgErr.Code != "P0001" || pgErr.Message != "immutable authorization history" {
			t.Fatalf("expected immutable audit rejection for %s: %v", statement, denied)
		}
	}
}

func runReviewedCutoverBrowser(t *testing.T, router http.Handler, operation string) authorization.WebReceipt {
	t.Helper()
	server := newInteractionBrowserServer(t, router)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "-e", reviewedCutoverBrowser(), server.URL, operation)
	cmd.Dir = "testdata/browser"
	output, err := cmd.Output()
	if err != nil {
		// Never forward Node/Playwright stderr, which can include page text,
		// submitted values, URLs and assertion operands.
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if diagnostic := cutoverDiagnostic.Find(exit.Stderr); diagnostic != nil {
				t.Fatalf("%s", diagnostic)
			}
		}
		t.Fatal("authorization_cutover_browser_test.go:0 phase=runner status=0")
	}
	var receipt authorization.WebReceipt
	if err := json.Unmarshal(output, &receipt); err != nil {
		t.Fatal("authorization_cutover_browser_test.go:0 phase=receipt status=0")
	}
	return receipt
}

var cutoverDiagnostic = regexp.MustCompile(`(?m)^authorization_cutover_browser_test\.go:[0-9]{1,5} phase=(launch|admin-login|pending|grants|assign|incomplete|activate|review|admin-access|disabled-login|editor-login|editor-access|create|receipt|effect) status=(0|[1-5][0-9]{2})$`)

// Pad the embedded script to keep its stack frames aligned with this file.
func reviewedCutoverBrowser() string {
	_, _, line, _ := runtime.Caller(0)
	return strings.Repeat("\n", line+1) + `
let phase = 'launch', status = 0;
function enter(next) { phase = next; status = 0; }
function fail(error) {
  const frame = String(error?.stack || '').match(/^\s*at .*(?:authorization_cutover_browser_test\.go|\[eval\]):(\d{1,5}):\d+\)?$/m);
  const line = frame ? Number(frame[1]) : 0;
  console.error('authorization_cutover_browser_test.go:' + line + ' phase=' + phase + ' status=' + status);
  process.exitCode = 1;
}
const assert = require('node:assert/strict');
const { chromium } = require('playwright-core');
const [base, original] = process.argv.slice(1);
const review = '/settings/authorization';
const grants = ['customer.create:A', 'customer.edit:A', 'customer.view:A'];
const accounts = [
  ['admin@test', 'Enabled', 'Administrator'],
  ['legacy@test', 'Enabled', 'Dispatcher'],
  ['disabled@test', 'Disabled', 'Technician']
];
async function visit(page, path, expected) {
  const response = await page.goto(base + path);
  status = response.status();
  assert.equal(status, expected);
  assert.equal(new URL(page.url()).pathname, path);
}
async function login(browser, email, enabled = true) {
  const context = await browser.newContext();
  const page = await context.newPage();
  await visit(page, '/login', 200);
  const form = page.locator('form[action="/login"]');
  await form.locator('[name=email]').fill(email);
  await form.locator('[name=password]').fill('PermissionFixture1!');
  const [response] = await Promise.all([page.waitForNavigation(), form.locator('button[type=submit]').click()]);
  status = response.status();
  const session = (await page.context().cookies()).some(c => c.name === 'session' && c.value);
  assert.equal(session, enabled);
  if (!enabled) {
    assert.equal(new URL(page.url()).searchParams.get('error'), 'invalid credentials');
    await page.goto(base + '/customers');
    assert.equal(new URL(page.url()).pathname, '/login');
  }
  return page;
}
function account(page, email) {
  return page.locator('article').filter({hasText: email});
}
function dispatcher(page) {
  return page.locator('form[action="/settings/authorization/roles"]:has(input[name=role_id][value="2"])');
}
async function submit(page, form, expected = 303) {
  const path = await form.getAttribute('action');
  status = 0;
  const [response] = await Promise.all([
    page.waitForResponse(r => r.request().method() === 'POST' && r.url() === base + path),
    form.locator('button:not([type=button])').click()
  ]);
  status = response.status();
  assert.equal(status, expected);
  if (expected === 303) assert.equal(response.headers().location, review);
}
async function activate(page) {
  enter('pending');
  await visit(page, '/customers', 503);
  await visit(page, review, 200);
  await page.getByText('pending explicit Administrator review', {exact:false}).waitFor();
  enter('grants');
  const role = dispatcher(page);
  assert.equal(await role.locator('[name=grant]:checked').count(), 0);
  await role.locator('summary').click();
  for (const grant of grants) await role.locator('[value="' + grant + '"]').check();
  await submit(page, role);
  await role.locator('details:not([open])').waitFor({state:'attached'});
  const cutover = page.locator('form[action="/settings/authorization/cutover"]');
  for (const [email, state, name] of accounts) {
    enter('assign');
    const card = account(page, email);
    await card.getByText('Account: ' + state, {exact:true}).waitFor();
    await card.getByText('Not yet reviewed', {exact:true}).waitFor();
    if (state === 'Disabled') {
      enter('incomplete');
      await cutover.locator('[name=confirmation]').fill('APPROVE CUTOVER');
      await submit(page, cutover, 409);
      // Discard the rejected confirmation if the browser retained the form.
      page.once('dialog', dialog => dialog.type() === 'beforeunload' ? dialog.accept() : dialog.dismiss());
      await visit(page, '/customers', 503);
      await visit(page, review, 200);
      enter('assign');
    }
    await card.locator('select[name=role_id]').selectOption({label:name});
    await submit(page, card.locator('form'));
    await card.getByText('Approved Role: ' + name, {exact:true}).waitFor();
  }
  enter('activate');
  await cutover.locator('[name=confirmation]').fill('APPROVE CUTOVER');
  await submit(page, cutover);
}
async function lookup(page, operation) {
  const response = await page.request.get(base + '/web-actions/' + operation);
  status = response.status();
  assert.equal(status, 200);
  const receipt = await response.json();
  assert.equal(receipt.operation_id, operation);
  return receipt;
}
(async () => {
  const browser = await chromium.launch({executablePath:process.env.BROWSER_EXECUTABLE || '/usr/bin/chromium',
    headless:true, args:['--no-sandbox']});
  try {
    enter('admin-login');
    let admin = await login(browser, 'admin@test');
    if (!original) {
      await activate(admin);
      // The ready page no longer has the submitted form. Read the confirmed
      // redirect target independently of same-page retained-input recovery.
      admin = await admin.context().newPage();
    }
    enter('review');
    await visit(admin, review, 200);
    assert.equal(await admin.locator('[name=confirmation]').count(), 0);
    for (const [email, state, name] of accounts) {
      const card = account(admin, email);
      await card.getByText('Account: ' + state, {exact:true}).waitFor();
      await card.getByText('Current Role: ' + name, {exact:true}).waitFor();
    }
    const checked = await dispatcher(admin).locator('[name=grant]:checked').evaluateAll(xs => xs.map(x => x.value));
    assert.deepEqual(checked.sort(), grants);
    enter('admin-access');
    await visit(admin, '/customers', 200);
    await visit(admin, '/customers/new', 200);
    await admin.locator('[name=billing_address_1]').waitFor({state:'attached'});
    enter('disabled-login');
    await login(browser, 'disabled@test', false);
    enter('editor-login');
    const editor = await login(browser, 'legacy@test');
    enter('editor-access');
    await visit(editor, review, 403);
    await visit(editor, '/customers', 200);
    await visit(editor, '/customers/new', 200);
    assert.equal(await editor.locator('[name=billing_address_1]').count(), 0);
    let operation = original;
    if (!operation) {
      enter('create');
      const form = editor.locator('form[action="/customers"]');
      operation = await form.locator('[name=operation_id]').inputValue();
      assert.ok(operation);
      assert.equal((await lookup(editor, operation)).disposition, 'unknown');
      await form.locator('[name=display_name]').fill('Reviewed browser customer');
      // The receipt points to the Customer, while the POST redirects to edit.
      // Both destinations identify the same effect.
      const [created] = await Promise.all([
        editor.waitForResponse(r => r.request().method() === 'POST' && r.url() === base + '/customers'),
        form.getByRole('button', {name:'Save and continue', exact:true}).click()]);
      status = created.status();
      assert.equal(status, 303);
      await editor.waitForURL(/\/customers\/\d+(?:\/edit)?$/);
    }
    enter('receipt');
    const receipt = await lookup(editor, operation);
    assert.equal(receipt.disposition, 'saved');
    assert.ok(receipt.effect_id > 0);
    assert.equal(receipt.location, '/customers/' + receipt.effect_id);
    if (!original) assert.ok([receipt.location, receipt.location + '/edit'].includes(new URL(editor.url()).pathname));
    assert.equal((await lookup(admin, operation)).disposition, 'unknown');
    enter('effect');
    const effect = await editor.context().newPage();
    await visit(effect, receipt.location + '/edit', 200);
    assert.equal(await effect.locator('[name=display_name]').inputValue(), 'Reviewed browser customer');
    process.stdout.write(JSON.stringify(receipt));
  } finally {
    await browser.close();
  }
})().catch(fail);
//# sourceURL=authorization_cutover_browser_test.go
`
}
