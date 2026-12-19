/**
 * 统一复制文本。
 *
 * navigator.clipboard 只在安全上下文（HTTPS / localhost / 127.0.0.1）可用，
 * 公网 IP + HTTP 访问时它不存在或直接抛错——这正是「本地能复制、公网点了
 * 没反应」的原因。失败时走 textarea + execCommand 兜底，并检查返回值，
 * 真失败就抛错，调用方必须提示手动复制，禁止假成功。
 */
export async function copyText(text: string): Promise<void> {
  if (!text) throw new Error('没有可复制的内容')

  if (typeof window !== 'undefined' && window.isSecureContext && navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return
    } catch {
      // 落到兜底
    }
  }

  if (!fallbackCopy(text)) {
    throw new Error('复制失败，请手动复制')
  }
}

function fallbackCopy(text: string): boolean {
  const ta = document.createElement('textarea')
  ta.value = text
  ta.setAttribute('readonly', '')
  // iOS Safari 需要 contentEditable + setSelectionRange 才能选中
  ta.contentEditable = 'true'
  ta.style.position = 'fixed'
  ta.style.top = '0'
  ta.style.left = '0'
  ta.style.width = '1px'
  ta.style.height = '1px'
  ta.style.padding = '0'
  ta.style.border = 'none'
  ta.style.outline = 'none'
  ta.style.boxShadow = 'none'
  ta.style.background = 'transparent'
  ta.style.opacity = '0'

  const prevFocus = document.activeElement as HTMLElement | null
  const selection = document.getSelection()
  const prevRange =
    selection && selection.rangeCount > 0 ? selection.getRangeAt(0).cloneRange() : null

  document.body.appendChild(ta)
  try {
    ta.focus({ preventScroll: true })
    ta.select()
    ta.setSelectionRange(0, text.length)
    return document.execCommand('copy')
  } catch {
    return false
  } finally {
    document.body.removeChild(ta)
    if (selection && prevRange) {
      selection.removeAllRanges()
      selection.addRange(prevRange)
    }
    prevFocus?.focus?.({ preventScroll: true })
  }
}
