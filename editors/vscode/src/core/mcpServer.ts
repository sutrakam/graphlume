// The command that starts GraphLume's MCP server for one project. Pure: the
// editor wiring that hands it to VS Code lives in ../mcpProvider.ts.

export interface ServeCommand {
  readonly command: string;
  readonly args: readonly string[];
  readonly cwd: string;
}

/** `graphlume --project=<root> serve`, run from the project root. */
export function serveCommandFor(binary: string, root: string): ServeCommand {
  return { command: binary, args: [`--project=${root}`, 'serve'], cwd: root };
}
