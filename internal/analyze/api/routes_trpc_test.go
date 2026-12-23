package api

import "testing"

func TestTRPCProcedures(t *testing.T) {
	src := `import { initTRPC } from '@trpc/server';
const t = initTRPC.create();
export const appRouter = t.router({
  health: t.procedure.query(() => 'ok'),
  user: t.router({
    byId: publicProcedure
      .input(z.object({ id: z.string() }))
      .query(({ input }) => input),
    create: protectedProcedure.input(z.object({ name: z.string() })).mutation(() => 1),
  }),
  feed: t.procedure.subscription(() => 1),
});
`
	rs := Extract("server/router.ts", []byte(src))
	wantRoutes(t, rs, "GET /trpc/health", "GET /trpc/user.byId", "POST /trpc/user.create")
	for _, r := range rs {
		if r.Framework != FrameworkTRPC {
			t.Fatalf("framework %q", r.Framework)
		}
	}
	// Procedure-shaped code with no tRPC in sight proves nothing.
	other := "const r = router({\n  go: publicProcedure.query(() => 1),\n});\n"
	wantRoutes(t, Extract("x.ts", []byte(other)))
}
