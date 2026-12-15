// The sealed view uses short excerpts of two local test messages on the wire.
const toggle = document.querySelector('#switch')
const chat = document.querySelector('#chat')
toggle.hidden = false
toggle.onclick = () => {
  const sealed = chat.classList.toggle('sealed')
  toggle.textContent = sealed ? 'Show messages' : 'Show ciphertext'
}

const dialog = document.querySelector('dialog')
const copy = document.querySelector('#copy')
const statusLine = dialog.querySelector('[role=status]')
const platforms = dialog.querySelectorAll('.platforms button')
function selectPlatform(button) {
  for (const option of platforms) {
    option.setAttribute('aria-pressed', String(button === option))
    document.getElementById(option.getAttribute('aria-controls')).hidden = option !== button
  }
  statusLine.textContent = ''
}
for (const button of platforms) button.onclick = () => selectPlatform(button)
if (navigator.userAgent.includes('Windows')) selectPlatform(platforms[1])
if (dialog.showModal) {
  document.querySelector('#install').onclick = event => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    statusLine.textContent = ''
    dialog.showModal()
  }
}
copy.onclick = async () => {
  const code = dialog.querySelector('div:not([hidden]) > pre > code')
  try {
    await navigator.clipboard.writeText(code.textContent)
    statusLine.textContent = 'Copied'
  } catch {
    const range = document.createRange()
    range.selectNodeContents(code)
    const selection = window.getSelection()
    selection.removeAllRanges()
    selection.addRange(range)
    statusLine.textContent = 'Press Ctrl+C or ⌘C'
  }
}
