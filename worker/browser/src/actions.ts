/**
 * Doing one thing to a page, the way a person would.
 *
 * Every action follows the same steps, which are the ones design section 9 lays
 * out: find the element, scroll it into view, wait until it is visible, enabled,
 * and no longer moving, act with human pacing, and hand back to the caller, which
 * waits for the page to settle and builds the diff.
 *
 * A page can open a dialog box in the middle of a click, and a page holding an
 * open dialog answers nothing at all, so every action is raced against a dialog
 * appearing. Without that race a single `confirm()` would hang the worker.
 */
import type { Locator, Page } from "playwright-core";
import { noSuchReference, wrongParameters } from "./errors.js";
import { findRef, type FoundTarget } from "./refs.js";
import {
  clickHoldMs,
  dragPath,
  mousePath,
  pauseMs,
  scrollDeltas,
  scrollPauseMs,
  wait,
  type Point,
} from "./pacing.js";
import { boxOf } from "./page-bridge.js";
import type { Session } from "./session.js";

/** How long to wait for an element to become ready to be acted on. */
const READY_LIMIT_MS = 8_000;

/** How often to look for a dialog while an action is running. */
const DIALOG_WATCH_MS = 25;

/**
 * Run an action, but stop waiting for it the moment a dialog opens. The action's
 * own promise is left to finish or fail on its own, because nothing is waiting on
 * it any more and an unwatched failure must not take the worker down.
 */
export async function actionOrDialog(
  session: Session,
  page: Page,
  work: () => Promise<void>,
): Promise<void> {
  const running = work();
  running.catch(() => {});
  let watch: NodeJS.Timeout | undefined;
  const dialogOpened = new Promise<void>((opened) => {
    watch = setInterval(() => {
      if (session.dialogOn(page) !== null) {
        opened();
      }
    }, DIALOG_WATCH_MS);
    watch.unref();
  });
  try {
    await Promise.race([running, dialogOpened]);
  } finally {
    clearInterval(watch);
  }
}

/** Find the element a ref points at, or fail with -32000 and a fresh snapshot. */
export async function targetOf(
  session: Session,
  page: Page,
  ref: string,
  freshSnapshot: () => Promise<Record<string, unknown>>,
): Promise<FoundTarget> {
  const found = await findRef(page, session.refs, ref);
  if (found === undefined) {
    throw noSuchReference(ref, await freshSnapshot());
  }
  if (found.how !== "by its ref") {
    session.log(`the ref ${ref} had gone stale and the element was found again ${found.how}.`);
  }
  return found;
}

/** Wait until an element is scrolled into view, visible, still, and enabled. */
async function readyToAct(locator: Locator): Promise<void> {
  await locator.scrollIntoViewIfNeeded({ timeout: READY_LIMIT_MS });
  await locator.waitFor({ state: "visible", timeout: READY_LIMIT_MS });
  if (!(await locator.isEnabled({ timeout: READY_LIMIT_MS }))) {
    await locator.waitFor({ state: "attached", timeout: READY_LIMIT_MS });
  }
}

/** The middle of an element, in the coordinates the mouse uses. */
async function middleOf(locator: Locator): Promise<Point | undefined> {
  const box = await locator.boundingBox({ timeout: READY_LIMIT_MS });
  return box === null ? undefined : { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

/** Move the mouse there along a curve and press the button for a human length of time. */
export async function pressMouseAt(session: Session, page: Page, at: Point): Promise<void> {
  const pacing = session.effectivePacing(page);
  const from = session.mouseAt();
  for (const step of mousePath(from, at, pacing, session.chance)) {
    await page.mouse.move(step.x, step.y);
  }
  session.mouseMovedTo(at);
  await page.mouse.down();
  const hold = clickHoldMs(pacing, session.chance);
  if (hold > 0) {
    await wait(hold);
  }
  await page.mouse.up();
}

/** Click one element. */
export async function clickTarget(session: Session, page: Page, target: FoundTarget): Promise<void> {
  await readyToAct(target.locator);
  const at = await middleOf(target.locator);
  if (at === undefined) {
    await target.locator.click({ timeout: READY_LIMIT_MS });
    return;
  }
  await pressMouseAt(session, page, at);
  const pause = pauseMs(session.effectivePacing(page), session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Click again at the place on the screen where the element was, and nowhere else. */
export async function clickAgainAtItsPlace(
  session: Session,
  page: Page,
  target: FoundTarget,
): Promise<boolean> {
  const box = await boxOf(target.frame, target.ref).catch(() => null);
  if (box === null || box.width === 0 || box.height === 0) {
    return false;
  }
  session.log("the click changed nothing, so the worker clicked it again at its place on the screen.");
  await pressMouseAt(session, page, {
    x: box.x + box.width / 2,
    y: box.y + box.height / 2,
  });
  return true;
}

/**
 * Click a point on the viewport, with the pacing a click on an element gets:
 * the mouse travels there along a curve, the button is held for a human length
 * of time, and the worker pauses before the next thing. There is no element to
 * wait for, because the model named pixels rather than a thing: a planet drawn
 * on a canvas is in no outline, and this is how it gets clicked.
 */
export async function clickAtPoint(session: Session, page: Page, at: Point): Promise<void> {
  await pressMouseAt(session, page, at);
  const pause = pauseMs(session.effectivePacing(page), session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Type into one element, one key at a time, with a small pause between keys. */
export async function typeIntoTarget(
  session: Session,
  page: Page,
  target: FoundTarget,
  text: string,
  clearFirst: boolean,
): Promise<void> {
  const pacing = session.effectivePacing(page);
  await readyToAct(target.locator);
  await target.locator.focus({ timeout: READY_LIMIT_MS });
  if (clearFirst) {
    // Emptying a field is not paced: there is nothing in an empty field for a
    // page to watch the speed of.
    await target.locator.fill("", { timeout: READY_LIMIT_MS });
  }
  const gaps = session.keyGaps(text.length, page);
  for (const [position, character] of [...text].entries()) {
    await page.keyboard.type(character);
    const gap = gaps[position] ?? 0;
    if (gap > 0) {
      await wait(gap);
    }
  }
  const pause = pauseMs(pacing, session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Common lowercase modifier and key aliases mapped to Playwright key names. */
const KEY_ALIASES: Readonly<Record<string, string>> = {
  ctrl: "Control",
  control: "Control",
  shift: "Shift",
  alt: "Alt",
  option: "Alt",
  meta: "Meta",
  cmd: "Meta",
  command: "Meta",
  super: "Meta",
  esc: "Escape",
  escape: "Escape",
  enter: "Enter",
  return: "Enter",
  space: "Space",
  spacebar: "Space",
  tab: "Tab",
  backspace: "Backspace",
  del: "Delete",
  delete: "Delete",
  up: "ArrowUp",
  down: "ArrowDown",
  left: "ArrowLeft",
  right: "ArrowRight",
  pgup: "PageUp",
  pageup: "PageUp",
  pgdn: "PageDown",
  pagedown: "PageDown",
  home: "Home",
  end: "End",
};

/** Normalize a key or "+"-joined chord (e.g. "ctrl+shift+r" -> "Control+Shift+r") for Playwright. */
export function normalizeKeyCombo(key: string): string {
  return key
    .split("+")
    .map((raw) => {
      const part = raw.trim();
      return KEY_ALIASES[part.toLowerCase()] ?? part;
    })
    .filter(Boolean)
    .join("+");
}

/** Key combos that mean reload in a desktop browser but are no-ops in Playwright keyboard.press. */
const RELOAD_KEYS: ReadonlySet<string> = new Set([
  "F5",
  "Control+r",
  "Control+R",
  "Control+Shift+r",
  "Control+Shift+R",
  "Meta+r",
  "Meta+R",
  "Meta+Shift+r",
  "Meta+Shift+R",
]);

/** Whether a key combo is a browser reload shortcut (F5, Ctrl+R, Cmd+R). */
export function isReloadKey(key: string): boolean {
  return RELOAD_KEYS.has(normalizeKeyCombo(key));
}

/** Reload the active page and wait for DOM content to load. */
export async function reloadPage(page: Page): Promise<void> {
  await page.reload({ waitUntil: "domcontentloaded", timeout: 30_000 });
}

/** Press one key or key combination, turning unknown key names into a parameter error rather than a Chrome crash. */
export async function pressOneKey(session: Session, page: Page, key: string): Promise<void> {
  const normalized = normalizeKeyCombo(key);
  if (RELOAD_KEYS.has(normalized)) {
    await reloadPage(page);
    return;
  }
  try {
    await page.keyboard.press(normalized);
  } catch (error) {
    if (error instanceof Error && error.message.includes("Unknown key")) {
      throw wrongParameters(`The press key "${key}" is not a key Playwright recognizes: ${error.message}`);
    }
    throw error;
  }
  const pause = pauseMs(session.effectivePacing(page), session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/**
 * Hold one key or "+"-joined chord (such as "Shift+KeyW") down for a real-time
 * stretch, always releasing pressed keys in reverse order on the way out.
 * Unknown key names fail cleanly as wrongParameters instead of restarting Chrome.
 */
export async function holdKey(
  session: Session,
  page: Page,
  key: string,
  durationMs: number,
): Promise<void> {
  const parts = normalizeKeyCombo(key).split("+").filter(Boolean);
  const pressed: string[] = [];
  try {
    for (const part of parts) {
      try {
        await page.keyboard.down(part);
      } catch (error) {
        if (error instanceof Error && error.message.includes("Unknown key")) {
          throw wrongParameters(`The hold key "${part}" in "${key}" is not a key Playwright recognizes: ${error.message}`);
        }
        throw error;
      }
      pressed.push(part);
    }
    await wait(durationMs);
  } finally {
    for (const part of pressed.reverse()) {
      await page.keyboard.up(part).catch(() => {});
    }
  }
  const pause = pauseMs(session.effectivePacing(page), session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Wait on the page for animations, physics, or timed state changes to play out. */
export async function waitOnPage(durationMs: number): Promise<void> {
  await wait(durationMs);
}

/** Scroll the page in steps, the way a person turns a wheel. */
export async function scrollInSteps(
  session: Session,
  page: Page,
  direction: "up" | "down",
  amount: number,
): Promise<void> {
  const pacing = session.effectivePacing(page);
  for (const delta of scrollDeltas(direction, amount)) {
    await page.mouse.wheel(0, delta);
    const sp = scrollPauseMs(pacing, session.chance);
    if (sp > 0) {
      await wait(sp);
    }
  }
  const pause = pauseMs(pacing, session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Move the mouse smoothly onto one element to reveal menus or hover states. */
export async function hoverTarget(
  session: Session,
  page: Page,
  target: FoundTarget,
): Promise<void> {
  const pacing = session.effectivePacing(page);
  await readyToAct(target.locator);
  const destination = await middleOf(target.locator);
  if (destination !== undefined) {
    for (const step of mousePath(session.mouseAt(), destination, pacing, session.chance)) {
      await page.mouse.move(step.x, step.y);
    }
    session.mouseMovedTo(destination);
  } else {
    await target.locator.hover({ timeout: READY_LIMIT_MS });
  }
  const pause = pauseMs(pacing, session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Move the mouse smoothly to a viewport coordinate. */
export async function hoverAtPoint(session: Session, page: Page, at: Point): Promise<void> {
  const pacing = session.effectivePacing(page);
  for (const step of mousePath(session.mouseAt(), at, pacing, session.chance)) {
    await page.mouse.move(step.x, step.y);
  }
  session.mouseMovedTo(at);
  const pause = pauseMs(pacing, session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Choose an option on a native <select> element by value or visible label. */
export async function selectOptionOnTarget(
  session: Session,
  target: FoundTarget,
  choice: string,
): Promise<void> {
  await readyToAct(target.locator);
  try {
    await target.locator.selectOption({ value: choice }, { timeout: READY_LIMIT_MS });
  } catch {
    await target.locator.selectOption({ label: choice }, { timeout: READY_LIMIT_MS });
  }
  const page = session.currentPageOrNone();
  const pacing = page ? session.effectivePacing(page) : session.pacing;
  const pause = pauseMs(pacing, session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Drag smoothly from one viewport point to another, always releasing the button. */
export async function dragPoints(
  session: Session,
  page: Page,
  from: Point,
  to: Point,
): Promise<void> {
  const pacing = session.effectivePacing(page);
  for (const step of mousePath(session.mouseAt(), from, pacing, session.chance)) {
    await page.mouse.move(step.x, step.y);
  }
  session.mouseMovedTo(from);
  await page.mouse.down();
  try {
    for (const step of dragPath(from, to, pacing, session.chance)) {
      await page.mouse.move(step.x, step.y);
    }
    session.mouseMovedTo(to);
  } finally {
    await page.mouse.up().catch(() => {});
  }
  const pause = pauseMs(pacing, session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}

/** Move to an optional viewport coordinate and emit a mouse wheel delta for zooming or scrolling. */
export async function wheelAtPoint(
  session: Session,
  page: Page,
  at: Point | undefined,
  deltaY: number,
): Promise<void> {
  if (at !== undefined) {
    await page.mouse.move(at.x, at.y);
    session.mouseMovedTo(at);
  }
  await page.mouse.wheel(0, deltaY);
  const pause = pauseMs(session.effectivePacing(page), session.chance);
  if (pause > 0) {
    await wait(pause);
  }
}
