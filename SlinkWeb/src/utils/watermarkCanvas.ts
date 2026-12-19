export type WmPosition = 'top-left' | 'top-right' | 'bottom-left' | 'bottom-right' | 'center'

export interface GroupPolicyLike {
  image_save_quality?: number
  is_enable_watermark?: number
  watermark_configs?: {
    driver?: string
    drivers?: Record<string, Record<string, unknown>>
  }
}

function parsePosition(v: unknown): WmPosition {
  const s = String(v ?? '').toLowerCase()
  if (['top-left', 'top-right', 'bottom-left', 'bottom-right', 'center'].includes(s)) {
    return s as WmPosition
  }
  return 'bottom-right'
}

function resolvePoint(
  w: number,
  h: number,
  ww: number,
  wh: number,
  pos: WmPosition,
  mx: number,
  my: number
) {
  switch (pos) {
    case 'top-left':
      return { x: mx, y: my }
    case 'top-right':
      return { x: w - ww - mx, y: my }
    case 'bottom-left':
      return { x: mx, y: h - wh - my }
    case 'center':
      return { x: (w - ww) / 2, y: (h - wh) / 2 }
    default:
      return { x: w - ww - mx, y: h - wh - my }
  }
}

function staticUrl(rel: string): string {
  const path = rel.replace(/^\/+/, '')
  if (/^https?:\/\//i.test(rel)) return rel
  return `${window.location.origin}/static/${path}`
}

async function loadImage(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    img.crossOrigin = 'anonymous'
    img.onload = () => resolve(img)
    img.onerror = () => reject(new Error(`无法加载图片: ${src}`))
    img.src = src
  })
}

/** 加载自定义水印字体；失败返回 false 降级系统字体（默认 2.ttf 多数部署并不存在，不能因此整图传不了） */
async function ensureFontLoaded(fontFile: string, family: string): Promise<boolean> {
  const f = fontFile.trim()
  if (!f) return false
  const face = new FontFace(family, `url(${staticUrl(f)})`)
  try {
    await face.load()
  } catch {
    return false
  }
  document.fonts.add(face)
  return true
}

/** 历史默认水印文字写死了他人域名，视为未配置，用站点名兜底 */
const LEGACY_PLACEHOLDER_TEXTS = new Set(['image.darkmagic.site', 'img.intplg.com'])

/**
 * 按全局策略中的 watermark_configs 在浏览器端叠加水印，返回可上传的 File。
 * GIF 仅处理首帧并转为 PNG；WebP 尽量保持 WebP（浏览器不支持编码时转 PNG，体积可能变大）。
 * 水印图/字体加载失败直接抛错，绝不静默上传无水印原图。
 */
export async function watermarkedFileFromPolicy(
  file: File,
  policy: GroupPolicyLike,
  textOverride?: string,
  fallbackText?: string
): Promise<File> {
  const wc = policy.watermark_configs
  const driver = String(wc?.driver ?? 'font').toLowerCase()
  let q = Number(policy.image_save_quality) || 85
  if (q < 1) q = 85
  if (q > 100) q = 100

  const bitmap = await createImageBitmap(file)
  const w = bitmap.width
  const h = bitmap.height
  if (w * h > 60_000_000) {
    bitmap.close()
    throw new Error(`图片尺寸过大（${w}×${h}），浏览器端加水印可能内存不足，请先缩小图片`)
  }
  const canvas = document.createElement('canvas')
  canvas.width = w
  canvas.height = h
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('Canvas 不可用')
  ctx.drawImage(bitmap, 0, 0)
  bitmap.close()

  if (driver === 'image') {
    const d = wc?.drivers?.image
    const rel = d?.image != null ? String(d.image) : ''
    if (!rel) throw new Error('水印配置缺少水印图路径（drivers.image.image）')
    let wmImg: HTMLImageElement
    try {
      wmImg = await loadImage(staticUrl(rel))
    } catch {
      throw new Error(`水印图加载失败：${rel}（请确认文件可通过 /static/ 访问）`)
    }
    let iw = wmImg.naturalWidth
    let ih = wmImg.naturalHeight
    const tw = Number(d?.width) || 0
    const th = Number(d?.height) || 0
    if (tw > 0 && th > 0) { iw = tw; ih = th }
    let op = Number(d?.opacity) || 100
    if (op <= 0) op = 100
    const pt = resolvePoint(w, h, iw, ih, parsePosition(d?.position), Number(d?.x) || 0, Number(d?.y) || 0)
    const rotate = Number(d?.rotate) || 0
    ctx.save()
    ctx.globalAlpha = Math.min(1, op / 100)
    if (rotate) {
      ctx.translate(pt.x + iw / 2, pt.y + ih / 2)
      ctx.rotate((rotate * Math.PI) / 180)
      ctx.drawImage(wmImg, -iw / 2, -ih / 2, iw, ih)
    } else {
      ctx.drawImage(wmImg, pt.x, pt.y, iw, ih)
    }
    ctx.restore()
  } else {
    const d = wc?.drivers?.font
    if (!d) throw new Error('水印配置缺少文字驱动参数（drivers.font）')
    {
      let text = textOverride != null && textOverride !== '' ? textOverride : String(d.text ?? '').trim()
      if (!text || LEGACY_PLACEHOLDER_TEXTS.has(text)) text = (fallbackText || '').trim()
      if (!text) throw new Error('水印配置缺少文字内容（drivers.font.text），请在上传策略里填写或手动输入覆盖文字')
      {
        const color = String(d.color ?? '#ffffff')
        const size = Number(d.size) || 24
        const pos = parsePosition(d.position)
        const mx = Number(d.x) || 0
        const my = Number(d.y) || 0
        const fontFile = d.font != null ? String(d.font) : ''
        const family = 'CustomWmFont'
        const fontLoaded = await ensureFontLoaded(fontFile, family)

        ctx.save()
        ctx.textBaseline = 'top'
        ctx.font = fontLoaded ? `${size}px ${family}, sans-serif` : `${size}px sans-serif`
        ctx.fillStyle = color
        const metrics = ctx.measureText(text)
        const tw = metrics.width
        const th = size * 1.25
        const pt = resolvePoint(w, h, tw, th, pos, mx, my)
        const angle = Number(d.angle) || 0
        if (angle) {
          ctx.translate(pt.x + tw / 2, pt.y + th / 2)
          ctx.rotate((angle * Math.PI) / 180)
          ctx.fillText(text, -tw / 2, -th / 2)
        } else {
          ctx.fillText(text, pt.x, pt.y)
        }
        ctx.restore()
      }
    }
  }

  const useJpeg = file.type === 'image/jpeg' || /\.jpe?g$/i.test(file.name)
  const useWebp = !useJpeg && (file.type === 'image/webp' || /\.webp$/i.test(file.name))
  const wantMime = useJpeg ? 'image/jpeg' : useWebp ? 'image/webp' : 'image/png'
  const blob = await new Promise<Blob>((resolve, reject) => {
    canvas.toBlob(
      (b) => (b ? resolve(b) : reject(new Error('导出图片失败'))),
      wantMime,
      wantMime === 'image/png' ? undefined : q / 100
    )
  })
  // 浏览器不支持 WebP 编码时 toBlob 会回退 PNG，以实际类型为准命名
  const mime = blob.type || wantMime
  const ext = mime === 'image/jpeg' ? '.jpg' : mime === 'image/webp' ? '.webp' : '.png'
  const base = file.name.replace(/\.[^.]+$/, '')
  return new File([blob], `${base}_wm${ext}`, { type: mime })
}
