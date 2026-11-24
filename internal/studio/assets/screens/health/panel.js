// Loading helper shared by the screens of this folder set (health, agents, tour): show nothing for 150 ms,
// then a skeleton of the final layout; then the data, or the right state (Not available, error with Retry).
import { mount } from '../../core/h.js';
import { isAbort, ToolNotRegisteredError } from '../../core/api.js';
import { SkeletonLines, NotAvailable, ErrorState } from '../../components/index.js';

/**
 * @param {HTMLElement} slot element whose children are replaced
 * @param {{run: () => Promise<any>, render: (data: any) => Node|Node[]|null, notAvailable?: {feature?: string, enabledBy: string},
 *   skeleton?: () => Node, onData?: (data: any) => void, onFail?: (err: any) => void, center?: boolean}} opts
 * @returns {() => Promise<void>} reload
 */
export function loadInto(slot, opts) {
  let seq = 0;
  async function go() {
    const mine = ++seq;
    let shown = false;
    const timer = setTimeout(() => { if (mine === seq && !shown) mount(slot, opts.skeleton ? opts.skeleton() : SkeletonLines({ widths: ['60%', '90%', '75%'] })); }, 150);
    try {
      const data = await opts.run();
      if (mine !== seq) return;
      shown = true;
      if (opts.onData) opts.onData(data);
      mount(slot, opts.render(data));
    } catch (err) {
      if (isAbort(err) || mine !== seq) return;
      shown = true;
      if (opts.onFail) opts.onFail(err);
      if (err instanceof ToolNotRegisteredError && opts.notAvailable) mount(slot, NotAvailable({ ...opts.notAvailable, center: opts.center }));
      else mount(slot, ErrorState({ error: err, onRetry: go }));
    } finally {
      clearTimeout(timer);
    }
  }
  go();
  return go;
}
