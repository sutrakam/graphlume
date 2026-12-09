-- GraphLume for Neovim: writes the GraphLume MCP server entry into the
-- config mcphub.nvim reads (used by avante and CodeCompanion).
--
-- graphlume-setup-args: setup --client mcphub.nvim --no-index --no-rules
local M = {}

local function setup_args(opts)
  local args = { opts.binary or "graphlume" }
  if opts.project then
    vim.list_extend(args, { "--project", opts.project })
  end
  vim.list_extend(args, { "setup", "--client", "mcphub.nvim", "--no-index", "--no-rules" })
  return args
end

--- Run `graphlume setup` for mcphub.nvim in the current working directory.
function M.configure(opts)
  opts = opts or {}
  local result = vim.system(setup_args(opts), { text = true, cwd = opts.project or vim.fn.getcwd() }):wait()
  if result.code ~= 0 then
    vim.notify("graphlume setup failed: " .. (result.stderr ~= "" and result.stderr or result.stdout), vim.log.levels.ERROR)
    return false
  end
  vim.notify("GraphLume MCP server registered for mcphub.nvim")
  return true
end

function M.setup(opts)
  vim.api.nvim_create_user_command("GraphlumeSetup", function()
    M.configure(opts)
  end, { desc = "Register the GraphLume MCP server with mcphub.nvim" })
end

return M
