// Generates one test per row of docs/internal/studio-click-inventory.csv.
// STUDIO_INVENTORY overrides the file; STUDIO_BOARD=Home,Graph limits it to some boards.

import * as path from 'path';
import { REPO_ROOT } from '../fixtures/env';
import { defineInventoryTests } from './generate';

defineInventoryTests({
  csv: process.env.STUDIO_INVENTORY || path.join(REPO_ROOT, 'docs', 'internal', 'studio-click-inventory.csv'),
});
