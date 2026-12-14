// 对话框打开后，把焦点放在第一个输入框，而不是右上角的关闭按钮。
export function focusDialogField() {
  const dialog = document.querySelector('dialog[open]')
  const field = dialog?.querySelector<HTMLElement>(
    'input:not([type="hidden"]):not([type="radio"]):not([type="checkbox"]), select, textarea',
  )
  field?.focus()
}

export function focusDialogFieldSoon() {
  requestAnimationFrame(() => focusDialogField())
}
