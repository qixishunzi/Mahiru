// A <label> around a Naive switch or checkbox and its text: Naive's controls
// are not native inputs, so a tap on the text would do nothing. A click on
// such a label (outside the control and outside other controls) is passed on
// to its one switch or checkbox.
const CONTROL = '.n-switch, .n-checkbox'
const INTERACTIVE = 'a, button, input, textarea, select, [contenteditable], .n-base-selection, .n-input, .n-input-number, ' + CONTROL

export function labelTarget(target: Element | null): HTMLElement | null {
  const label = target?.closest('label')
  if (!label || label.htmlFor) return null
  if (target?.closest(INTERACTIVE)) return null
  if (label.querySelector('input, textarea, select')) return null
  const ctrls = label.querySelectorAll<HTMLElement>(CONTROL)
  if (ctrls.length !== 1) return null
  const c = ctrls[0]
  if (c.classList.contains('n-switch--disabled') || c.classList.contains('n-checkbox--disabled')) return null
  return c
}

export function installLabelToggle(doc: Document = document) {
  doc.addEventListener('click', (e) => {
    const c = labelTarget(e.target instanceof Element ? e.target : null)
    if (c) c.click()
  })
}
