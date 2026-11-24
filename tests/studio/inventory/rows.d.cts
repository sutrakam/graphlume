export interface InventoryRow {
  line: number;
  board: string;
  id: string;
  kind: string;
  label: string;
  goesTo: string;
  stateHandler: string;
  expectedEffect: string;
  testId: string;
  accessibleName: string;
  role: string;
  within: string;
  arrange: string;
}
export function parseCsv(text: string): string[][];
export function loadRows(file: string): InventoryRow[];
export function unspecifiedReason(row: InventoryRow): string;
export type RowKind = { kind: 'unspecified' } | { kind: 'not-in-product'; reason: string } | { kind: 'hidden'; capability: string; reason: string } | { kind: 'specified' };
export function rowKind(row: InventoryRow): RowKind;
