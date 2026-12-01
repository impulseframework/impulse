import { signal, WritableSignal } from '@angular/core';
import { VirtualScrollConfig } from './grid-types';
import { VirtualScrollState } from './grid-virtual-scroll';

// A list that draws only the rows in view keeps the height of each row it has drawn, by
// the row's place in the list, and takes a row it has not drawn yet at the average of
// those (or at the height its config gives). It draws as many rows as the viewport holds
// of the shortest it has read, five more over and under them, and leaves above and below
// them exactly the room the rows not drawn take. The viewport here is 400 high and the
// padding 5 unless a case says otherwise.
describe('a list that draws only the rows in view', () => {
  let rows: WritableSignal<number>;
  let config: WritableSignal<VirtualScrollConfig>;
  let list: VirtualScrollState;

  /** A list of so many rows, with this config, in a viewport this high. */
  const listOf = (count: number, given: VirtualScrollConfig = {}, viewport = 400): VirtualScrollState => {
    rows = signal(count);
    config = signal(given);
    list = new VirtualScrollState(rows, config);
    list.setViewportHeight(viewport);
    return list;
  };
  /** So many heights of one value. */
  const of = (count: number, height: number): number[] => {
    return new Array<number>(count).fill(height);
  };
  /** Fifty heights, 40 at each even place and 80 at each odd one. */
  const evenAndOdd = (): number[] => {
    return Array.from({ length: 50 }, (_, place) => (place % 2 === 0 ? 40 : 80));
  };
  /** Where the list stands: the rows it draws and the room above and below them. */
  const drawn = (): { start: number; end: number; top: number; bottom: number } => {
    const { start, end } = list.range();
    return { start, end, top: list.topPadding(), bottom: list.bottomPadding() };
  };

  it('draws the first fifty rows, and no room around them, before it has read any', () => {
    listOf(200);
    expect(drawn()).toEqual({ start: 0, end: 50, top: 0, bottom: 0 });

    listOf(20);
    expect(drawn()).toEqual({ start: 0, end: 20, top: 0, bottom: 0 });
  });

  it('takes the average of the first rows it reads for the rows it has not', () => {
    listOf(60);
    expect(list.read(0, evenAndOdd(), 0)).toEqual({ changed: true, moved: 0 });

    // Ten rows of the shortest, 40, and five more. Under them places 15 to 49 as read,
    // 2120, and ten places at the average, 60.
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 2720 });
  });

  it('leaves exactly the room of the rows it does not draw', () => {
    listOf(60);
    list.read(0, evenAndOdd(), 0);
    list.setScrollTop(600);
    expect(drawn()).toEqual({ start: 5, end: 25, top: 280, bottom: 2120 });

    const heightOf = (place: number): number => (place < 50 ? (place % 2 === 0 ? 40 : 80) : 60);
    for (let scrollTop = 0; scrollTop <= 3200; scrollTop += 40) {
      list.setScrollTop(scrollTop);
      const { start, end, top, bottom } = drawn();
      let rowsDrawn = 0;
      for (let place = start; place < end; place++) {
        rowsDrawn += heightOf(place);
      }
      expect(top + rowsDrawn + bottom, `at ${scrollTop}`).toBe(3600);
    }
  });

  it('keeps the average while a row it has not read is over the first row it draws', () => {
    listOf(200);
    list.read(0, of(50, 40), 0);
    // Places 95 to 99 are over the row at 4000, place 100: each 60 taller than it was taken to be.
    expect(list.read(95, of(20, 100), 4000)).toEqual({ changed: true, moved: 300 });

    list.setScrollTop(4300);
    // Under the rows drawn, 85 places at 40.
    expect(drawn()).toEqual({ start: 95, end: 115, top: 3800, bottom: 3400 });
  });

  it('takes the average again where no row it has not read is over the first row it draws', () => {
    listOf(60);
    list.read(0, of(10, 40), 0);
    list.read(10, of(10, 80), 0);

    // Under the rows drawn, five places at 80 and forty at the average, 60.
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 2800 });
  });

  it('is moved only by rows over the row in view first', () => {
    listOf(200);
    list.read(0, of(50, 40), 0);
    list.read(95, of(20, 100), 4000);

    expect(list.read(95, of(20, 100), 4000)).toEqual({ changed: false, moved: 0 });
    // Place 100 is in view first: places 105 to 114 are under it.
    expect(list.read(95, [...of(10, 100), ...of(10, 120)], 4300)).toEqual({ changed: true, moved: 0 });
    // Places 95 to 99 are over it, each 20 taller.
    expect(list.read(95, [...of(5, 120), ...of(5, 100), ...of(10, 120)], 4300)).toEqual({
      changed: true,
      moved: 100,
    });
  });

  it('forgets the heights after the rows drawn where they are laid out anew', () => {
    listOf(60);
    list.read(0, of(50, 40), 0);
    list.read(0, of(15, 56), 0);

    // Forty-seven places at 56: the rows read anew and the average of them.
    expect(drawn()).toEqual({ start: 0, end: 13, top: 0, bottom: 2632 });
  });

  it('forgets nothing where it reads only rows it had not read', () => {
    listOf(60);
    list.read(30, of(20, 40), 0);
    list.read(0, of(20, 60), 0);

    // Places 30 to 49 keep their 40; the twenty unread at the average, 50.
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 2100 });
  });

  it('forgets nothing for a row that was only out of date', () => {
    listOf(200);
    list.read(0, of(50, 40), 0);
    // Laid out anew: places 40 to 49 are forgotten.
    list.read(30, of(10, 56), 1200);
    // Places 20 to 29 were read before that, and are only out of date.
    expect(list.read(20, of(10, 56), 800)).toEqual({ changed: true, moved: 0 });

    list.setScrollTop(0);
    // Places 15 to 19 at 40, places 20 to 39 at 56, and 160 places at the average, 48.
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 9000 });
  });

  it('takes a row it has not read at the height its config gives, and one it has read at its own', () => {
    listOf(200, { rowHeight: 48 }, 480);
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 8880 });

    list.read(0, of(15, 60), 0);
    // The rows read count at 60, the others still at 48.
    expect(drawn()).toEqual({ start: 0, end: 13, top: 0, bottom: 9000 });
  });

  it('keeps no height that is not one, and none within a hundredth of a pixel of the one it holds', () => {
    listOf(60);
    expect(list.read(0, [0, -40, Number.NaN], 0)).toEqual({ changed: false, moved: 0 });
    expect(drawn()).toEqual({ start: 0, end: 50, top: 0, bottom: 0 });

    list.read(0, of(50, 40), 0);
    expect(list.read(0, [40.005, 39.995], 0)).toEqual({ changed: false, moved: 0 });
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 1800 });
  });

  it('stops at its ends', () => {
    listOf(60);
    list.read(0, of(50, 40), 0);

    list.setScrollTop(99999);
    expect(drawn()).toEqual({ start: 45, end: 60, top: 1800, bottom: 0 });
    list.setScrollTop(-50);
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 1800 });
  });

  it('keeps the heights of rows it no longer has, for when it has them again', () => {
    listOf(60);
    list.read(0, evenAndOdd(), 0);

    rows.set(10);
    expect(drawn()).toEqual({ start: 0, end: 10, top: 0, bottom: 0 });
    rows.set(60);
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 2720 });
  });

  it('draws as many more rows over and under those in view as its config says', () => {
    listOf(60, { virtualizedPadding: 2 });
    list.read(0, evenAndOdd(), 0);
    list.setScrollTop(600);

    expect(list.range()).toEqual({ start: 8, end: 22 });
  });

  it('finds its place in a long list', () => {
    listOf(50000);
    list.read(0, of(50, 40), 0);
    list.setScrollTop(1000000);

    expect(drawn()).toEqual({ start: 24995, end: 25015, top: 999800, bottom: 999400 });
  });

  it('reads a long list first far from its top as one read from its top', () => {
    listOf(50000);
    list.read(0, of(50, 40), 0);
    list.setScrollTop(1000000);
    // Places 24995 to 24999 are over the row in view first, each 20 taller than taken.
    expect(list.read(24995, of(20, 60), 1000000)).toEqual({ changed: true, moved: 100 });

    // The average stands at 40: places 50 to 24994 hold nothing.
    list.setScrollTop(1000100);
    expect(drawn()).toEqual({ start: 24995, end: 25015, top: 999800, bottom: 999400 });
  });

  it('counts a place whose height was forgotten as not read', () => {
    listOf(200);
    list.read(0, of(50, 40), 0);
    // Laid out anew: places 10 to 49 are forgotten.
    list.read(0, of(10, 56), 0);
    expect(list.read(30, of(10, 100), 0)).toEqual({ changed: true, moved: 0 });

    // The average stands at 56: places 10 to 29 hold nothing over the first row drawn.
    expect(drawn()).toEqual({ start: 0, end: 13, top: 0, bottom: 10912 });
  });

  it('takes its average of the rows it has', () => {
    listOf(60);
    list.read(0, of(10, 40), 0);
    list.read(40, of(10, 100), 0);
    rows.set(30);
    list.read(10, of(10, 60), 0);
    // The average is 50, of places 0 to 19 alone.
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 800 });

    rows.set(60);
    // Places 40 to 49 still hold their 100.
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 2800 });
    list.read(20, of(10, 60), 0);
    // The average is 65, of the forty places that hold a height.
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 3200 });
  });

  it('keeps the heights it has read when it has more rows', () => {
    listOf(60);
    list.read(0, evenAndOdd(), 0);
    rows.set(200);
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 11120 });

    expect(list.read(60, of(10, 100), 0)).toEqual({ changed: true, moved: 0 });
    expect(drawn()).toEqual({ start: 0, end: 15, top: 0, bottom: 11520 });
  });
});
