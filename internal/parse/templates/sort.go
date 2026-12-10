package templates

import "sort"

func sortUses(u []Use) {
	sort.SliceStable(u, func(i, j int) bool {
		if u[i].Line != u[j].Line {
			return u[i].Line < u[j].Line
		}
		return u[i].Col < u[j].Col
	})
}
