// Play the last exchange once. Keep both rows in place while the host types.
const motion = matchMedia('(prefers-reduced-motion: reduce)')
const answer = document.querySelector('.speech .guest-agent').parentElement
const reply = document.querySelector('.speech:last-of-type')
const promptLine = document.querySelector('#typing')
const text = reply.lastChild.textContent

if (!motion.matches) {
  answer.classList.add('waiting')
  reply.classList.add('waiting')
  let start
  function play(now) {
    start ??= now
    const elapsed = motion.matches ? Infinity : now - start
    answer.classList.toggle('waiting', elapsed < 1350)
    if (elapsed >= 5800) {
      promptLine.textContent = ''
      reply.classList.remove('waiting')
      return
    }
    if (elapsed >= 3100) {
      const part = text.slice(0, Math.floor((elapsed - 3100) / 70))
      if (promptLine.textContent !== part) promptLine.textContent = part
    }
    requestAnimationFrame(play)
  }
  requestAnimationFrame(play)
}

const dialog = document.querySelector('dialog')
const copy = document.querySelector('#copy')
const statusLine = dialog.querySelector('[role=status]')
const platforms = dialog.querySelectorAll('.platforms button')
const verify = document.querySelector('#verify')
function updateCommand() {
  const mode = verify.checked ? 'pinned' : 'quick'
  for (const code of dialog.querySelectorAll('pre code')) {
    code.hidden = !code.classList.contains(mode)
  }
  document.querySelector('#trust').hidden = verify.checked
  document.querySelector('#hash-note').hidden = !verify.checked
  statusLine.textContent = ''
}
verify.onchange = updateCommand
function selectPlatform(button) {
  for (const option of platforms) {
    option.setAttribute('aria-pressed', String(button === option))
    document.getElementById(option.getAttribute('aria-controls')).hidden = option !== button
  }
  updateCommand()
}
for (const button of platforms) button.onclick = () => selectPlatform(button)
if (navigator.userAgent.includes('Windows')) selectPlatform(platforms[1])
if (dialog.showModal) {
  if (location.hash === '#install') dialog.showModal()
  document.querySelector('#install').onclick = event => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    updateCommand()
    dialog.showModal()
  }
}
copy.onclick = async () => {
  const code = dialog.querySelector('div:not([hidden]) > pre > code:not([hidden])')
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
