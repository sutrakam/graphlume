// Offers `graphlume serve` to VS Code's MCP support, so an agent in the
// editor can use the index without the user writing an MCP config by hand.

import * as vscode from 'vscode';

import { serveCommandFor } from './core/mcpServer';
import { binaryPath, currentProjectRoot } from './config';

/** Must match `contributes.mcpServerDefinitionProviders[].id` in package.json. */
export const MCP_PROVIDER_ID = 'graphlume.mcpServer';

// The MCP API arrived in VS Code 1.101; the extension targets 1.90 so forks
// on older releases can install it. These are the parts it uses, and on an
// editor without them the provider is simply not registered.
interface McpStdioDefinition {
  cwd?: vscode.Uri;
}
interface McpApi {
  McpStdioServerDefinition: new (label: string, command: string, args: string[]) => McpStdioDefinition;
  lm: {
    registerMcpServerDefinitionProvider(
      id: string,
      provider: {
        onDidChangeMcpServerDefinitions: vscode.Event<void>;
        provideMcpServerDefinitions(): McpStdioDefinition[];
      },
    ): vscode.Disposable;
  };
}

/** The editor's MCP API, or undefined on a release before VS Code 1.101. */
export function mcpApi(api: unknown = vscode): McpApi | undefined {
  const candidate = api as Partial<McpApi> & { lm?: Partial<McpApi['lm']> };
  if (typeof candidate.McpStdioServerDefinition !== 'function' ||
      typeof candidate.lm?.registerMcpServerDefinitionProvider !== 'function') {
    return undefined;
  }
  return candidate as McpApi;
}

export function registerMcpProvider(): { dispose(): void } {
  const api = mcpApi();
  if (api === undefined) {
    return { dispose: () => undefined };
  }
  const changed = new vscode.EventEmitter<void>();
  const registration = api.lm.registerMcpServerDefinitionProvider(MCP_PROVIDER_ID, {
    onDidChangeMcpServerDefinitions: changed.event,
    provideMcpServerDefinitions: () => {
      const root = currentProjectRoot();
      if (root === undefined) {
        return [];
      }
      const serve = serveCommandFor(binaryPath(), root);
      const definition = new api.McpStdioServerDefinition('GraphLume', serve.command, [...serve.args]);
      definition.cwd = vscode.Uri.file(serve.cwd);
      return [definition];
    },
  });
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
