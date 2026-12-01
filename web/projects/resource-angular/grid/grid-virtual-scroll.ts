import { computed, Signal, signal } from '@angular/core';
import { VirtualScrollConfig } from './grid-types';

const DEFAULT_VIRTUALIZED_PADDING = 5;

/** Number of rows rendered up front, before a row height has been measured, to sample for the average. */
export const INITIAL_PROBE_ROW_COUNT = 50;

/** How far a height read may be from the one a place holds and still be the same, in pixels. */
const SAME_HEIGHT = 0.01;

export interface VirtualRange {
  start: number;
  end: number;
}

/** Where the places of the list are, worked out once for the heights and the row count as they stand. */
interface Layout {
  /** The top of each place, by place, and at the row count's place the list's length. */
  tops: Float64Array;
  /** The least height a place holds, or the assumed height where none holds one. */
  shortest: number;
}

/**
 * Tracks scroll position and viewport size for a virtualized table body, and derives the
 * slice of rows that should actually be rendered (padded above/below by `virtualizedPadding`
 * rows). Rows may differ in height. A row is known by its place, its index in the rows the
 * list has, and the model keeps the height each place was last read at (`read`): a new
 * page, a sort or a filter keeps them, so the same rows drawn again are placed where they
 * were. A place that holds no height counts at the assumed height: `rowHeight` where the
 * config sets it, otherwise the average of the heights read. The rows rendered are as many
 * as the viewport holds of the shortest row read, so a read changes which rows are drawn
 * only where it finds a shorter one, and the spacers above and below them are exactly the
 * places they stand for. Before anything is read and with no `rowHeight`, the first
 * INITIAL_PROBE_ROW_COUNT rows are rendered and read.
 *
 * Where the places are is worked out in one pass, kept until a read takes a height, the
 * assumed height changes or the row count changes; a scroll alone finds its place by
 * halving, and walks nothing.
 */
export class VirtualScrollState {
  private readonly scrollTop = signal(0);
  private readonly viewportHeight = signal(0);
  /** The height each place was last read at, by place; nothing where it has not been read or was forgotten. */
  private readonly heights: (number | undefined)[] = [];
  /** The layout count each place's height was read under, by place. */
  private readonly readUnder: number[] = [];
  /** How many times the rows have been laid out anew (`read`). */
  private layoutCount = 0;
  /** Goes up whenever a place takes a height or forgets one, so that what is worked out from them is again. */
  private readonly taken = signal(0);
  /** The average the model took of the heights read, which a place that holds none counts at where the config sets no `rowHeight`. */
  private readonly average = signal<number | undefined>(undefined);

  constructor(
    private readonly rowCount: Signal<number>,
    private readonly config: Signal<VirtualScrollConfig>,
  ) {}

  readonly padding = computed(() => this.config().virtualizedPadding ?? DEFAULT_VIRTUALIZED_PADDING);

  /** The height a place that holds none counts at: the config's `rowHeight`, else the average taken; none before either. */
  private readonly assumed = computed<number | undefined>(() => this.config().rowHeight ?? this.average());

  private readonly layout = computed<Layout | undefined>(() => {
    this.taken();
    const count = this.rowCount();
    const assumed = this.assumed();
    if (!assumed || !count) {
      return undefined;
    }
    const tops = new Float64Array(count + 1);
    let shortest = Infinity;
    for (let place = 0; place < count; place++) {
      const held = this.heights[place];
      if (held !== undefined && held < shortest) {
        shortest = held;
      }
      tops[place + 1] = tops[place] + (held ?? assumed);
    }
    return { tops, shortest: shortest === Infinity ? assumed : shortest };
  });

  readonly range = computed<VirtualRange>(() => {
    const total = this.rowCount();
    const layout = this.layout();

    if (layout === undefined) {
      return { start: 0, end: Math.min(total, INITIAL_PROBE_ROW_COUNT) };
    }

    const padding = this.padding();
    const count = Math.ceil(this.viewportHeight() / layout.shortest);
    // Clamp the first row in view so the window can't be pushed past the last row: without
    // this, scrolling beyond the natural end keeps growing `start` (since `end` is already
    // clamped to `total`), eventually passing `end` and rendering zero rows while the top
    // spacer balloons to fill the extra scroll distance - an ever-growing dead zone past
    // the last row that snaps back the moment you scroll up again.
    const firstInView = Math.min(Math.max(0, total - count), placeAt(layout.tops, total, this.scrollTop()));
    const start = Math.max(0, firstInView - padding);
    const end = Math.min(total, firstInView + count + padding);
    return { start, end };
  });

  readonly topPadding = computed(() => this.layout()?.tops[this.range().start] ?? 0);
  readonly bottomPadding = computed(() => {
    const layout = this.layout();
    return layout === undefined ? 0 : layout.tops[this.rowCount()] - layout.tops[this.range().end];
  });

  setScrollTop(scrollTop: number): void {
    this.scrollTop.set(scrollTop);
  }

  setViewportHeight(height: number): void {
    this.viewportHeight.set(height);
  }

  /**
   * Says that the rows drawn from place `first` on were read at `heights`, in order, while
   * the frame was scrolled to `scrollTop`. A place takes the height read where it held none
   * or held another, by more than a hundredth of a pixel; a height that is not a number
   * over 0, or of a place past the rows, is not taken. Where a place that takes held a
   * height read since the rows were last laid out anew, they have been again: the heights
   * of the places after the rows drawn are forgotten, since those rows would now be drawn
   * at other heights. A place that held one read before that was only out of date. The
   * average is taken again where the config sets no `rowHeight`, unless a place over the
   * first row drawn holds no height: the room over the rows drawn would change under them.
   *
   * Answers whether any place took a height, and how much the places over the row that was
   * in view first at `scrollTop` changed by: the frame's content over that row moved by
   * that much. A read that takes nothing changes nothing.
   */
  read(first: number, heights: readonly number[], scrollTop: number): { changed: boolean; moved: number } {
    const count = this.rowCount();
    const assumedBefore = this.assumed();
    const layoutBefore = this.layout();
    const inView = layoutBefore === undefined ? undefined : placeAt(layoutBefore.tops, count, scrollTop);
    const takes: { place: number; height: number; was: number | undefined }[] = [];
    let anew = false;
    heights.forEach((height, index) => {
      const place = first + index;
      if (place >= count || !Number.isFinite(height) || height <= 0) {
        return;
      }
      const held = this.heights[place];
      if (held === undefined || Math.abs(held - height) > SAME_HEIGHT) {
        takes.push({ place, height, was: held });
        anew ||= held !== undefined && this.readUnder[place] === this.layoutCount;
      }
    });
    if (anew) {
      this.layoutCount++;
    }
    heights.forEach((height, index) => {
      const place = first + index;
      if (place < count && Number.isFinite(height) && height > 0) {
        this.readUnder[place] = this.layoutCount;
      }
    });
    if (takes.length === 0) {
      return { changed: false, moved: 0 };
    }
    let moved = 0;
    for (const { place, height, was } of takes) {
      this.heights[place] = height;
      // Over the row in view first, a place that held nothing counted at the assumed height.
      const counted = was ?? assumedBefore;
      if (inView !== undefined && place < inView && counted !== undefined) {
        moved += height - counted;
      }
    }
    if (anew) {
      this.heights.length = Math.min(this.heights.length, first + heights.length);
      this.readUnder.length = Math.min(this.readUnder.length, first + heights.length);
    }
    if (this.config().rowHeight === undefined) {
      this.takeAverage(first, count);
    }
    this.taken.update((times) => times + 1);
    return { changed: true, moved };
  }

  /**
   * Takes the average of the heights the places under the row count hold, where none has
   * been taken yet or every place before `first` holds a height.
   */
  private takeAverage(first: number, count: number): void {
    let sum = 0;
    let held = 0;
    let allBefore = true;
    for (let place = 0; place < count; place++) {
      const height = this.heights[place];
      if (height === undefined) {
        allBefore &&= place >= first;
        continue;
      }
      sum += height;
      held++;
    }
    if (held > 0 && (this.average() === undefined || allBefore)) {
      this.average.set(sum / held);
    }
  }
}

/**
 * The place at `y` among the first `count` places whose tops are `tops`: the one whose top
 * is at or above `y` and whose end is below it, place 0 for a `y` over the list, and the
 * last place for one at or past its end. Found by halving.
 */
function placeAt(tops: Float64Array, count: number, y: number): number {
  if (y >= tops[count]) {
    return count - 1;
  }
  let low = 0;
  let high = count - 1;
  while (low < high) {
    const middle = (low + high + 1) >> 1;
    if (tops[middle] <= y) {
      low = middle;
    } else {
      high = middle - 1;
    }
  }
  return low;
}
