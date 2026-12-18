package parse

import (
	"testing"
)

// An entry of a GraphQL resolver map is the resolver of its field: a method of
// the type, whose calls are its own.
func TestGraphQLResolverMapEntries(t *testing.T) {
	src := `module.exports = {
  Query: {
    launch: (_, { id }, { dataSources }) =>
      dataSources.launchAPI.getLaunchById({ launchId: id }),
  },
  Launch: {
    isBooked: async (launch, _, { dataSources }) =>
      dataSources.userAPI.isBookedOnLaunch({ launchId: launch.id }),
  },
};
const theme = { Colors: { dark: () => 1 } };
`
	for _, lang := range []string{"javascript", "typescript"} {
		file := "server/src/resolvers.js"
		if lang == "typescript" {
			file = "server/src/resolvers.ts"
		}
		res := parseScript(t, lang, file, src)
		got := map[string]string{}
		lines := map[string][2]int{}
		for _, s := range res.Symbols {
			got[s.Name] = string(s.Kind) + " " + s.FQN
			lines[s.Name] = [2]int{s.Range.Start.Line, s.Range.End.Line}
		}
		for name, want := range map[string]string{
			"launch":   "method " + file + ":Query.launch",
			"isBooked": "method " + file + ":Launch.isBooked",
		} {
			if got[name] != want {
				t.Errorf("%s: %s is %q, want %q", lang, name, got[name], want)
			}
		}
		if l := lines["isBooked"]; l != [2]int{7, 8} {
			t.Errorf("%s: isBooked spans lines %v, want 7-8", lang, l)
		}
		if q, ok := got["dark"]; ok {
			t.Errorf("%s: a nested literal beside no root type defines dark (%s)", lang, q)
		}
		for _, ref := range res.References {
			owner := map[string]string{"getLaunchById": "launch", "isBookedOnLaunch": "isBooked"}[ref.Name]
			if owner == "" {
				continue
			}
			if l := lines[owner]; ref.Range.Start.Line < l[0] || ref.Range.Start.Line > l[1] {
				t.Errorf("%s: the call of %s at line %d is outside %s (%v)", lang, ref.Name, ref.Range.Start.Line, owner, l)
			}
		}
	}
}

// An RTK Query endpoint is a function named after it; a call-valued entry
// anywhere else defines nothing.
func TestRTKQueryEndpoints(t *testing.T) {
	src := `import { createApi, fetchBaseQuery } from '@reduxjs/toolkit/query/react'

export const apiSlice = createApi({
  reducerPath: 'api',
  baseQuery: fetchBaseQuery({ baseUrl: '/fakeApi' }),
  endpoints: (builder) => ({
    getPost: builder.query({
      query: (postId) => ` + "`/posts/${postId}`" + `,
    }),
    editPost: builder.mutation({ query: (post) => ({ url: 'posts', method: 'PATCH' }) }),
  }),
})
export const other = { routes: (b) => ({ home: b.query({}) }), x: make.query() }
const api2 = createApi({ endpoints: build => { return { list: build.query({}) } } })
`
	res := parseScript(t, "javascript", "src/api/apiSlice.js", src)
	got := map[string]string{}
	for _, s := range res.Symbols {
		got[s.Name] = string(s.Kind)
	}
	for _, name := range []string{"getPost", "editPost", "list"} {
		if got[name] != "function" {
			t.Errorf("endpoint %s is %q, want a function", name, got[name])
		}
	}
	for _, name := range []string{"home", "x", "baseQuery"} {
		if k, ok := got[name]; ok {
			t.Errorf("%s is not an endpoint and is defined as %s", name, k)
		}
	}
}
