# graphlume.nvim

A small Lua module that registers the GraphLume MCP server with
[mcphub.nvim](https://github.com/ravitemer/mcphub.nvim) by running
`graphlume setup --client mcphub.nvim`.

```lua
require("graphlume").setup({ binary = "graphlume" })
```

Then run `:GraphlumeSetup` in a project. The module needs `graphlume` on your
PATH and mcphub.nvim installed (its config directory must exist).
