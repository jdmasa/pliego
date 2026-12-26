// "New version" banner (docs/desktop.md, "Updates"). Called from test.js.
import { wantsBanner, updateBanner } from '../js/ui/update-banner.js';

export async function run(check) {
  const info = { enabled: true, newer: true, latest: '0.2.0', current: '0.1.0', url: 'https://github.com/jdmasa/pliego/releases/tag/v0.2.0' };
  check('update: a newer release shows the banner', wantsBanner(info, null));
  check('update: "Not now" hides it for that version only', !wantsBanner(info, '0.2.0') && wantsBanner({ ...info, latest: '0.3.0' }, '0.2.0'));
  check('update: nothing when off, not newer or without a page', !wantsBanner({ ...info, enabled: false }, null)
    && !wantsBanner({ ...info, newer: false }, null) && !wantsBanner({ ...info, url: '' }, null));
  const off = updateBanner({ update: { enabled: false } });
  check('update: with the check off the banner stays hidden and asks nothing', off.el.hidden && (await off.check(true)) === null);
}
