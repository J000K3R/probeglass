/**
 * The dashboard's dialogs, kept out of the document while they are closed.
 *
 * A password manager that offers to fill a field lays its menu over the page, and
 * looks at every <dialog> in the document to stay on top of it. Bitwarden counts
 * those looks and, past a handful, warns that the page is fighting it and turns its
 * menu off. The dashboard has more than a dozen dialogs and shows one or two, so the
 * closed ones wait here, where a page's scripts can find them and nothing else does.
 */
const parked = document.createDocumentFragment();

/** find is document.querySelector that also knows the closed dialogs. */
export const find = (selector) => document.querySelector(selector) ?? parked.querySelector(selector);

/** findAll is document.querySelectorAll, closed dialogs included. */
export const findAll = (selector) => [...document.querySelectorAll(selector), ...parked.querySelectorAll(selector)];

/** everywhere is what has to be walked to reach the whole dashboard. */
export const everywhere = () => [document, parked];

/** parkDialogs takes the closed dialogs out and has each come and go by itself. */
export function parkDialogs() {
  for (const dialog of document.querySelectorAll('dialog')) {
    dialog.showModal = () => {
      if (!dialog.isConnected) document.body.append(dialog);
      HTMLDialogElement.prototype.showModal.call(dialog);
    };
    // The event comes a moment after the closing. By then the dialog may be open again.
    dialog.addEventListener('close', () => { if (!dialog.open) parked.append(dialog); });
    if (!dialog.open) parked.append(dialog);
  }
}
