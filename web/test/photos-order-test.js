// Photos tab order: by EXIF shot date (oldest first, file date when missing), or by name.
// Called from test.js: await (await import('./photos-order-test.js')).run(check)

import { PhotosTab, photoTime } from '../js/editor/drawer-photos.js';

export async function run(check) {
  const media = [
    { path: 'images/IMG_10.jpg', taken: '2023-08-15T18:42:07', modified: '2025-01-01T00:00:00Z' },
    { path: 'images/IMG_2.jpg', taken: '2023-08-16T09:00:00', modified: '2020-01-01T00:00:00Z' },
    { path: 'images/scan.png', modified: '2021-03-01T12:00:00Z' }, // no shot date: file date
    { path: 'images/odd.jpg' }, // nothing: last
    { path: 'other/not-a-photo.jpg', taken: '2000-01-01T00:00:00' },
  ];
  const tab = new PhotosTab({ project: { media } });
  tab.order = 'date';
  const byDate = tab.media().map((m) => m.path.slice(7));
  check('photos order: by shot date, file date when missing, unknown last', byDate.join() === 'scan.png,IMG_10.jpg,IMG_2.jpg,odd.jpg', byDate.join());
  tab.order = 'name';
  const byName = tab.media().map((m) => m.path.slice(7));
  check('photos order: by name, numbers in natural order', byName.join() === 'IMG_2.jpg,IMG_10.jpg,odd.jpg,scan.png', byName.join());
  check('photos order: photoTime reads the camera date as local time', photoTime(media[0]) === new Date(2023, 7, 15, 18, 42, 7).getTime());
}
