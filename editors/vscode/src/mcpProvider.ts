// Offers `graphlume serve` to VS Code's MCP support, so an agent in the
// editor can use the index without the user writing an MCP config by hand.

import * as vscode from 'vscode';

import { serveCommandFor } from './core/mcpServer';
import { binaryPath, currentProjectRoot } from './config';

/** Must match `contributes.mcpServerDefinitionProviders[].id` in package.json. */
export const MCP_PROVIDER_ID = 'graphlume.mcpServer';

export function registerMcpProvider(): { dispose(): void } {
  const changed = new vscode.EventEmitter<void>();
  const provider: vscode.McpServerDefinitionProvider = {
    onDidChangeMcpServerDefinitions: changed.event,
    provideMcpServerDefinitions: () => {
      const root = currentProjectRoot();
      if (root === undefined) {
        return [];
      }
      const serve = serveCommandFor(binaryPath(), root);
      const definition = new vscode.McpStdioServerDefinition('GraphLume', serve.command, [...serve.args]);
      definition.cwd = vscode.Uri.file(serve.cwd);
      return [definition];
    },
  };
  const registration = vscode.lm.registerMcpServerDefinitionProvider(MCP_PROVIDER_ID, provider);
  const listener = vscode.workspace.onDidChangeConfiguration((event) => {
    if (event.affectsConfiguration('graphlume.path')) {
      changed.fire();
    }
  });
  return {
    dispose: () => {
      registration.dispose();
      listener.dispose();
      changed.dispose();
    },
  };
}
