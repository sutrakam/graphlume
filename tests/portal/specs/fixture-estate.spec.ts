import { test, expect } from '../fixtures/portal';

test.describe('fixture', () => {
  test.skip(({ viewport }) => viewport!.width !== 1440, 'the fixture does not depend on width');

  test('the estate links checkout-api to payments-core, and both are registered', async ({ request }) => {
    const base = process.env.PORTAL_URL!;
    const res = await request.post(`${base}api/v1/tools/estate`, { data: { action: 'links' } });
    expect(res.status()).toBe(200);
    const body = await res.json();
    expect(body.is_error).toBe(false);
    expect(body.result.page.total).toBeGreaterThanOrEqual(3);
    const names = (body.result.items as { name: string }[]).map((i) => i.name);
    expect(names).toContain('checkout-api:publish');

    const hub = new URL(base).origin;
    const projects = await (await request.get(`${hub}/api/v1/hub/projects`)).json();
    const paths = (projects.projects as { path: string }[]).map((p) => p.path);
    const members = JSON.parse(process.env.PORTAL_MEMBERS!);
    expect(paths).toEqual(expect.arrayContaining([members['checkout-api'], members['payments-core']]));
  });
});
