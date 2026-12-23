package pipeline

import (
	"slices"
	"testing"
)

const (
	prismaMappedSchema = "model UserProfile {\n  id Int @id\n  @@map(\"profiles\")\n}\n"
	prismaMappedClient = "import { PrismaClient } from \"@prisma/client\";\n\n" +
		"const prisma = new PrismaClient();\n\n" +
		"export async function list() {\n  return prisma.userProfile.findMany();\n}\n"
)

// TestPrismaClientQueriesBindToTheMappedTable: the schema declares a mapped
// model's table under its @@map name, and the client names the model
// (`prisma.userProfile`, staged as user_profile). The query once bound to
// nothing, so one table was two: `profiles`, declared and never read, and
// `user_profile`, read and never declared.
func TestPrismaClientQueriesBindToTheMappedTable(t *testing.T) {
	h := newHarness(t, map[string]string{
		"prisma/schema.prisma": prismaMappedSchema,
		"src/users.ts":         prismaMappedClient,
	})
	h.fullResolve(false)
	state := h.bindState()
	want := "table src/users.ts user_profile bound table:profiles"
	if !slices.Contains(state, want) {
		t.Errorf("bindings %q, want %q", state, want)
	}
}
