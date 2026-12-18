package api

import "testing"

// Apollo Client's InMemoryCache type policies spell `Query: { fields: {...} }`
// like a resolver map; they configure the client's cache and are no route.
func TestApolloTypePoliciesAreNoResolvers(t *testing.T) {
	src := `import { InMemoryCache } from '@apollo/client';
export const cache = new InMemoryCache({
  typePolicies: {
    Query: {
      fields: {
        isLoggedIn: { read() { return true; } },
      }
    }
  }
});
`
	if got := Extract("client/src/cache.ts", []byte(src)); len(got) != 0 {
		t.Fatalf("routes = %v, want none", routeFacts(got))
	}
	resolvers := `const resolvers = {
  Query: {
    launches: async (_, args) => [],
    me(_, __, { dataSources }) { return null; },
  },
};
module.exports = resolvers;
`
	if got := Extract("server/src/resolvers.js", []byte(resolvers)); len(got) != 2 {
		t.Fatalf("resolver routes = %v, want 2", routeFacts(got))
	}
}
