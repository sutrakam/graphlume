// Where each mock board lives in the product, used to arrange a row's starting state when the CSV
// does not give its own `arrange`. Plan section 7. Overlays are opened by a key press or a click.

// The fixture's symbol of the mock's Symbol board (the mock draws PaymentService.Capture), with its file so the name is unique.
const SYMBOL = process.env.STUDIO_SYMBOL || 'PaymentService.Capture?path=services/checkout-api/internal/payments/service.go&line=49';

export const BOARD_ARRANGE: Record<string, string> = {
  Home: 'goto=#/',
  Main: 'goto=#/',
  Rail: 'goto=#/',
  TopBar: 'goto=#/',
  RailSlim: 'goto=#/; click=button:Collapse sidebar',
  Palette: 'goto=#/; press=/; type=capture',
  Navigation: 'goto=#/; click=button:/^Change project or folder scope/',
  Graph: 'goto=#/graph',
  Structure: 'goto=#/folders?focus=services/checkout-api',
  Symbol: `goto=#/symbol/${SYMBOL}`,
  Inventory: 'goto=#/data',
  Tour: 'goto=#/tour/entry-points/1',
  Health: 'goto=#/health',
  Pack: 'goto=#/pack?task=Fix%20the%20capture%20retry',
  Refactor: 'goto=#/refactor/rename?name=PaymentService.Capture&to=CapturePayment',
  Review: 'goto=#/prs/HEAD~4..HEAD',
  Policy: 'goto=#/rules',
  Estate: 'goto=#/services',
  Supply: 'goto=#/deps',
  Ownership: 'goto=#/people',
  Agents: 'goto=#/agents',
  Admin: 'goto=#/admin',
  Onboarding: 'goto=#/setup',
  Settings: 'goto=#/settings',
  Access: 'goto=#/help',
};

export function arrangeFor(board: string, explicit: string): string {
  if (explicit) return explicit.startsWith('#') ? `goto=${explicit}` : explicit; // a bare start_route is a hash
  return BOARD_ARRANGE[board] ?? 'goto=#/';
}
