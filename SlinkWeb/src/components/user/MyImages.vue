<template>
  <PageLayout
    title="我的图片"
    description="查看和管理您上传的所有图片"
    icon-class="fa fa-picture-o"
  >
    <div class="mobile-page-title">图库</div>
    <div class="action-bar">
      <div class="search-box">
        <input
          type="text"
          placeholder="搜索图片名称（回车搜索）..."
          class="search-input"
          v-model="searchKeyword"
          @keyup.enter="handleSearch"
        >
        <i class="fa fa-search search-icon"></i>
      </div>
      <button type="button" class="mobile-select-btn" @click="toggleSelectMode">{{ selectMode ? '取消' : '选择' }}</button>
      <div class="batch-actions">
        <label class="select-all">
          <input type="checkbox" :checked="allPageSelected" @change="toggleSelectPage" /> 全选本页
        </label>
        <button type="button" class="batch-delete-btn" :disabled="selectedIds.size === 0 || batchDeleting" @click="handleBatchDelete">
          <i class="fa fa-trash mr-1"></i>批量删除（{{ selectedIds.size }}）
        </button>
      </div>
      <div class="loading-indicator" v-if="loading">
        <i class="fa fa-spinner fa-spin"></i>
        加载中...
      </div>
    </div>

    <div v-if="images.length === 0 && !loading" class="empty-state">
      <p>{{ searchKeyword ? '没有找到匹配的图片' : '暂无图片，去上传页添加吧' }}</p>
    </div>

    <div class="images-grid">
      <div
        v-for="image in images"
        :key="image.id"
        class="image-card"
        :class="{ selected: selectedIds.has(image.id) }"
        @contextmenu.prevent="showContextMenu($event, image)"
        @click="onCardClick(image)"
        @touchstart.passive="onPressStart(image)"
        @touchend.passive="onPressEnd"
        @touchmove.passive="onPressEnd"
      >
        <div class="image-container">
          <img
            :src="thumbSrc(image)"
            :alt="image.origin_name"
            class="image-thumbnail"
            loading="lazy"
            @error="onThumbError($event, image)"
          >
          <label class="select-checkbox" :class="{ 'in-select-mode': selectMode }" @click.stop>
            <input type="checkbox" :checked="selectedIds.has(image.id)" @change="toggleSelect(image.id)" />
          </label>
          <div class="image-overlay">
            <div class="overlay-actions">
              <button class="action-btn" @click.stop="handleView(image)" title="查看原图">
                <i class="fa fa-eye"></i>
              </button>
              <button class="action-btn" @click.stop="handleCopyLink(image, 'url')" title="复制链接">
                <i class="fa fa-link"></i>
              </button>
              <button class="action-btn" @click.stop="openShare(image)" title="分享">
                <i class="fa fa-share-alt"></i>
              </button>
              <button class="action-btn" @click.stop="openRename(image)" title="重命名">
                <i class="fa fa-edit"></i>
              </button>
            </div>
          </div>
          <button class="delete-btn" @click.stop="handleDelete(image)" title="删除图片">
            <i class="fa fa-trash"></i>
          </button>
        </div>
        <div class="image-info">
          <div class="image-name" :title="image.origin_name">{{ image.origin_name }}</div>
          <div class="image-meta">
            <span class="image-size">{{ formatFileSize(image.size) }}</span>
            <span class="image-type">{{ image.mimetype }}</span>
          </div>
        </div>
      </div>
    </div>

    <div v-if="contextMenu.show" class="context-menu" :style="{ left: contextMenu.x + 'px', top: contextMenu.y + 'px' }">
      <div class="menu-item" @click="handleView(contextMenu.image)"><i class="fa fa-eye"></i>查看原图</div>
      <div class="menu-item" @click="handleCopyLink(contextMenu.image, 'url')"><i class="fa fa-link"></i>复制链接</div>
      <div class="menu-item" @click="handleCopyLink(contextMenu.image, 'html')"><i class="fa fa-code"></i>复制HTML</div>
      <div class="menu-item" @click="handleCopyLink(contextMenu.image, 'markdown')"><i class="fa fa-file-text"></i>复制Markdown</div>
      <div class="menu-item" @click="handleCopyLink(contextMenu.image, 'bbcode')"><i class="fa fa-code"></i>复制BBCode</div>
      <div class="menu-item" @click="openShare(contextMenu.image)"><i class="fa fa-share-alt"></i>分享</div>
      <div class="menu-item" @click="openRename(contextMenu.image)"><i class="fa fa-edit"></i>重命名</div>
      <div class="menu-separator"></div>
      <div class="menu-item delete" @click="handleDelete(contextMenu.image)"><i class="fa fa-trash"></i>删除图片</div>
    </div>

    <div v-if="selectMode" class="mobile-batch-bar">
      <span>已选 {{ selectedIds.size }} 张</span>
      <button type="button" @click="toggleSelectPage">{{ allPageSelected ? '取消全选' : '全选' }}</button>
      <button type="button" class="bar-delete" :disabled="selectedIds.size === 0 || batchDeleting" @click="handleBatchDelete">删除</button>
    </div>

    <div class="pagination">
      <button class="page-btn" :disabled="currentPage === 1" @click="prevPage">
        <i class="fa fa-chevron-left"></i>
      </button>
      <span class="page-info">第 {{ currentPage }} 页，共 {{ totalPages }} 页（总计 {{ totalImages }} 张图片）</span>
      <button class="page-btn" :disabled="currentPage >= totalPages" @click="nextPage">
        <i class="fa fa-chevron-right"></i>
      </button>
    </div>

    <div v-if="renameOpen" class="rename-overlay" @click.self="renameOpen = false">
      <div class="rename-dialog" role="dialog" aria-modal="true">
        <h3 class="rename-title">重命名图片</h3>
        <input v-model="renameValue" class="rename-input" type="text" maxlength="255" @keyup.enter="submitRename" />
        <div class="rename-actions">
          <button type="button" class="btn-cancel" @click="renameOpen = false">取消</button>
          <button type="button" class="btn-save" :disabled="renameSaving" @click="submitRename">
            {{ renameSaving ? '保存中…' : '保存' }}
          </button>
        </div>
      </div>
    </div>

    <ShareDialog
      v-if="shareTarget"
      :image-id="shareTarget.id"
      :image-name="shareTarget.origin_name"
      @close="shareTarget = null"
    />

    <ImagePreviewModal
      v-if="preview.show"
      :url="preview.url"
      :name="preview.name"
      :has-prev="preview.index > 0"
      :has-next="preview.index < images.length - 1"
      @prev="stepPreview(-1)"
      @next="stepPreview(1)"
      @close="preview.show = false"
    />
  </PageLayout>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { imageAPI } from '../../api'
import PageLayout from '../admin/PageLayout.vue'
import ImagePreviewModal from '../common/ImagePreviewModal.vue'
import ShareDialog from '../common/ShareDialog.vue'
import { useMessage } from '../../composables/useMessage'
import { copyText } from '../../utils/copy'
import { errorMessage } from '../../utils/request'

const PAGE_SIZE = 20
const searchKeyword = ref('')
const appliedKeyword = ref('')
const currentPage = ref(1)
const totalPages = ref(1)
const loading = ref(false)
const batchDeleting = ref(false)
const images = ref<any[]>([])
const totalImages = ref(0)
const selectedIds = ref<Set<number>>(new Set())

const { toast, confirm } = useMessage()

const contextMenu = ref({ show: false, x: 0, y: 0, image: null as any })
const preview = ref({ show: false, url: '', name: '', index: 0 })
const selectMode = ref(false)
const shareTarget = ref<any>(null)
const renameOpen = ref(false)
const renameTarget = ref<any>(null)
const renameValue = ref('')
const renameSaving = ref(false)

const allPageSelected = computed(
  () => images.value.length > 0 && images.value.every((i) => selectedIds.value.has(i.id))
)

const formatFileSize = (size: number) => {
  if (!size) return '0 KB'
  if (size < 1) return (size * 1024).toFixed(2) + ' KB'
  return size.toFixed(2) + ' MB'
}

const fixImageUrl = (url?: string): string => (url ? url.replace(/\\/g, '/') : '')

/** 缩略图优先 thumbnail_url（后端可能不提供/已移除），失败回退原图 */
const thumbSrc = (image: any) => fixImageUrl(image.links?.thumbnail_url || image.links?.url || '')
const onThumbError = (e: Event, image: any) => {
  const el = e.target as HTMLImageElement
  const original = fixImageUrl(image.links?.url || '')
  if (original && el.src !== new URL(original, window.location.href).href) {
    el.src = original
  }
}

const loadImages = async () => {
  loading.value = true
  try {
    // 服务端搜索：完全以后端分页结果为准，不再前端二次过滤
    // （后端按 origin_name/name/path 搜，二次过滤会让总数与列表不一致）
    const response = await imageAPI.getImageList(currentPage.value, PAGE_SIZE, appliedKeyword.value || undefined)
    if (response.data.status) {
      const list: any[] = Array.isArray(response.data.data) ? response.data.data : []
      const total = (response.data as any).total ?? list.length
      images.value = list
      totalImages.value = total
      totalPages.value = Math.max(1, Math.ceil(total / PAGE_SIZE))
      // 清理已不在本页的选中项，避免误删看不见的图片
      const pageIds = new Set(list.map((i) => i.id))
      selectedIds.value = new Set([...selectedIds.value].filter((id) => pageIds.has(id)))
    }
  } catch (error: any) {
    toast.error(errorMessage(error, '加载图片列表失败'))
  } finally {
    loading.value = false
  }
}

const handleSearch = () => {
  appliedKeyword.value = searchKeyword.value.trim()
  currentPage.value = 1
  loadImages()
}

const toggleSelect = (id: number) => {
  const next = new Set(selectedIds.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selectedIds.value = next
}
const toggleSelectPage = () => {
  selectedIds.value = allPageSelected.value ? new Set() : new Set(images.value.map((i) => i.id))
}

const showContextMenu = (event: MouseEvent, image: any) => {
  contextMenu.value = { show: true, x: event.clientX, y: event.clientY, image }
}
const hideContextMenu = () => { contextMenu.value.show = false }

onMounted(() => {
  loadImages()
  document.addEventListener('click', hideContextMenu)
})
onUnmounted(() => document.removeEventListener('click', hideContextMenu))

const handleView = (image: any) => {
  hideContextMenu()
  preview.value = { show: true, url: fixImageUrl(image.links?.url || ''), name: image.origin_name || '', index: Math.max(0, images.value.indexOf(image)) }
}
const stepPreview = (d: number) => {
  const i = preview.value.index + d
  if (i < 0 || i >= images.value.length) return
  handleView(images.value[i])
}
// 移动端多选：长按进入，点选切换；桌面保持原点击预览
let pressTimer: ReturnType<typeof setTimeout> | null = null
let longPressed = false
const onPressStart = (image: any) => {
  longPressed = false
  pressTimer = setTimeout(() => {
    longPressed = true
    selectMode.value = true
    if (!selectedIds.value.has(image.id)) toggleSelect(image.id)
    navigator.vibrate?.(10)
  }, 480)
}
const onPressEnd = () => { if (pressTimer) clearTimeout(pressTimer) }
const onCardClick = (image: any) => {
  if (longPressed) { longPressed = false; return }
  if (selectMode.value && window.innerWidth < 768) toggleSelect(image.id)
  else handleView(image)
}
const toggleSelectMode = () => {
  selectMode.value = !selectMode.value
  if (!selectMode.value) selectedIds.value = new Set()
}

// 链接生成带转义，避免文件名注入 HTML/Markdown
const escapeHtml = (s: string) =>
  s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
const escapeMd = (s: string) => s.replace(/([\\[\]])/g, '\\$1')

function buildLink(image: any, type: string): string {
  const url = fixImageUrl(image.links?.url || '')
  const name = String(image.origin_name || 'image')
  switch (type) {
    case 'html': return `<img src="${escapeHtml(url)}" alt="${escapeHtml(name)}" title="${escapeHtml(name)}" />`
    case 'markdown': return `![${escapeMd(name)}](${url})`
    case 'bbcode': return `[img]${url}[/img]`
    default: return url
  }
}

const handleCopyLink = async (image: any, linkType: string = 'url') => {
  hideContextMenu()
  const link = buildLink(image, linkType)
  try {
    await copyText(link)
    toast.success('链接已复制到剪贴板！')
  } catch {
    toast.error('复制失败，请手动复制链接')
  }
}

const openShare = (image: any) => {
  hideContextMenu()
  shareTarget.value = image
}

const openRename = (image: any) => {
  hideContextMenu()
  renameTarget.value = image
  renameValue.value = image.origin_name || ''
  renameOpen.value = true
}

const submitRename = async () => {
  const img = renameTarget.value
  const name = renameValue.value.trim()
  if (!img || !name) {
    toast.warning('名称不能为空')
    return
  }
  renameSaving.value = true
  try {
    const res = await imageAPI.renameImage(img.id, name)
    if (res.data?.status) {
      toast.success('已重命名')
      renameOpen.value = false
      await loadImages()
    } else {
      toast.error(res.data?.message || '重命名失败')
    }
  } catch (e: any) {
    toast.error(e?.response?.data?.message || e?.response?.data?.error || '重命名失败')
  } finally {
    renameSaving.value = false
  }
}

const handleDelete = async (image: any) => {
  hideContextMenu()
  const confirmed = await confirm.danger(`确定要删除图片 "${image.origin_name}" 吗？此操作不可恢复。`, '删除图片')
  if (!confirmed) return
  try {
    const response = await imageAPI.deleteImage(image.id)
    if (response.data.status) {
      toast.success('删除成功！')
      // 本页删空且不是第一页时回退一页
      if (images.value.length === 1 && currentPage.value > 1) currentPage.value--
      await loadImages()
    } else {
      toast.error(`删除失败：${response.data.message || '未知错误'}`)
    }
  } catch (error: any) {
    toast.error(`删除失败，请重试：${errorMessage(error, '未知错误')}`)
  }
}

const handleBatchDelete = async () => {
  const ids = [...selectedIds.value]
  if (!ids.length || batchDeleting.value) return
  const confirmed = await confirm.danger(`确定要批量删除选中的 ${ids.length} 张图片吗？此操作不可恢复。`, '批量删除')
  if (!confirmed) return
  batchDeleting.value = true
  try {
    const res = await imageAPI.batchDeleteImages(ids)
    if (res.data?.status) {
      const failed: number[] = res.data.data?.failed_ids || []
      toast.success(failed.length ? `已删除 ${ids.length - failed.length} 张，${failed.length} 张失败` : `已删除 ${ids.length} 张`)
      selectedIds.value = new Set()
      if (images.value.length === ids.length && currentPage.value > 1) currentPage.value--
      await loadImages()
    } else {
      toast.error(res.data?.message || '批量删除失败')
    }
  } catch (e: any) {
    toast.error(e?.response?.data?.message || '批量删除失败')
  } finally {
    batchDeleting.value = false
  }
}

const prevPage = () => {
  if (currentPage.value > 1) {
    currentPage.value--
    loadImages()
  }
}
const nextPage = () => {
  if (currentPage.value < totalPages.value) {
    currentPage.value++
    loadImages()
  }
}
</script>


<style scoped>
.my-images {
  max-width: 1200px;
  margin: 0 auto;
}

.page-header {
  margin-bottom: 24px;
}

.action-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 24px;
}



.search-box {
  position: relative;
  width: 300px;
}

.search-input {
  width: 100%;
  padding: 10px 40px 10px 12px;
  border: 1px solid #d1d5db;
  border-radius: 6px;
  font-size: 14px;
  background-color: #f9fafb;
}

.search-input:focus {
  outline: none;
  border-color: #3b82f6;
  background-color: white;
}

.search-icon {
  position: absolute;
  right: 12px;
  top: 50%;
  transform: translateY(-50%);
  color: #9ca3af;
}

/* 图片网格 */
.images-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(250px, 1fr));
  gap: 20px;
  margin-bottom: 32px;
}

.image-card {
  background-color: white;
  border-radius: 8px;
  box-shadow: 0 1px 3px rgba(0,0,0,0.05);
  overflow: hidden;
  cursor: pointer;
  transition: all 0.2s;
}

.image-card:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(0,0,0,0.1);
}

.image-container {
  position: relative;
  height: 150px;
  overflow: hidden;
}

.image-thumbnail {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.image-overlay {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background-color: rgba(0,0,0,0.5);
  display: flex;
  align-items: center;
  justify-content: center;
  opacity: 0;
  transition: opacity 0.2s;
}

.image-card:hover .image-overlay {
  opacity: 1;
}

.overlay-actions {
  display: flex;
  gap: 8px;
}

.action-btn {
  width: 36px;
  height: 36px;
  border-radius: 50%;
  background-color: white;
  border: none;
  color: #374151;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: all 0.2s;
}

.action-btn:hover {
  background-color: #3b82f6;
  color: white;
}

.delete-btn {
  position: absolute;
  top: 8px;
  right: 8px;
  width: 32px;
  height: 32px;
  border-radius: 50%;
  background-color: rgba(239, 68, 68, 0.9);
  color: white;
  border: none;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: all 0.2s;
  opacity: 0;
}

.image-card:hover .delete-btn {
  opacity: 1;
}

.delete-btn:hover {
  background-color: #dc2626;
  transform: scale(1.1);
}

/* 右键菜单 */
.context-menu {
  position: fixed;
  background-color: white;
  border-radius: 8px;
  box-shadow: 0 4px 12px rgba(0,0,0,0.15);
  border: 1px solid #e5e7eb;
  z-index: 1000;
  min-width: 160px;
  padding: 8px 0;
}

.menu-item {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 16px;
  cursor: pointer;
  font-size: 14px;
  color: #374151;
  transition: background-color 0.2s;
}

.menu-item:hover {
  background-color: #f9fafb;
}

.menu-item.delete {
  color: #dc2626;
}

.menu-item.delete:hover {
  background-color: #fef2f2;
}

.menu-separator {
  height: 1px;
  background-color: #e5e7eb;
  margin: 4px 0;
}

/* 加载指示器 */
.loading-indicator {
  display: flex;
  align-items: center;
  gap: 8px;
  color: #6b7280;
  font-size: 14px;
}

/* 调试信息 */
.debug-info {
  background-color: #fef3c7;
  border: 1px solid #f59e0b;
  border-radius: 8px;
  padding: 16px;
  margin-bottom: 24px;
  color: #92400e;
}

.debug-info p {
  margin: 4px 0;
  font-size: 14px;
}

.image-info {
  padding: 12px;
}

.image-name {
  font-size: 14px;
  font-weight: 500;
  color: #374151;
  margin-bottom: 4px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.image-meta {
  display: flex;
  justify-content: space-between;
  font-size: 12px;
  color: #6b7280;
  margin-bottom: 8px;
}



/* 分页 */
.pagination {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 16px;
}

.page-btn {
  width: 36px;
  height: 36px;
  border-radius: 6px;
  background-color: white;
  border: 1px solid #d1d5db;
  color: #374151;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: all 0.2s;
}

.page-btn:hover:not(:disabled) {
  background-color: #3b82f6;
  color: white;
  border-color: #3b82f6;
}

.page-btn:disabled {
  background-color: #f9fafb;
  color: #9ca3af;
  cursor: not-allowed;
}

.page-info {
  font-size: 14px;
  color: #6b7280;
}

/* 响应式设计 */
@media (max-width: 768px) {
  .action-bar {
    flex-direction: column;
    gap: 16px;
    align-items: stretch;
  }
  
  .search-box {
    width: 100%;
  }
  
  .images-grid {
    grid-template-columns: repeat(2, 1fr);
    gap: 10px;
  }
  .batch-actions {
    flex-wrap: wrap;
    gap: 10px;
  }
  
  .image-container {
    height: 120px;
  }
}
.batch-actions { display:flex; align-items:center; gap:14px; }
.select-all { font-size:14px; color:#4b5563; display:inline-flex; gap:6px; align-items:center; cursor:pointer; }
.batch-delete-btn { padding:8px 16px; background:#fff; color:#dc2626; border:1px solid #fecaca; border-radius:8px; cursor:pointer; font-size:14px; }
.batch-delete-btn:disabled { opacity:.55; cursor:not-allowed; }
.empty-state { text-align:center; color:#9ca3af; padding:48px 0; }
.image-card.selected { outline:2px solid #3b82f6; outline-offset:-2px; }
.select-checkbox { position:absolute; top:8px; left:8px; z-index:2; background:rgba(255,255,255,.9); border-radius:6px; padding:3px 5px; cursor:pointer; }
.rename-overlay { position:fixed; inset:0; background:rgba(0,0,0,.45); display:flex; align-items:center; justify-content:center; z-index:60; padding:16px; }
.rename-dialog { background:#fff; border-radius:12px; padding:24px; width:100%; max-width:420px; }
.rename-title { font-size:16px; font-weight:700; margin:0 0 14px; color:#1f2937; }
.rename-input { width:100%; box-sizing:border-box; padding:10px 12px; border:1px solid #d1d5db; border-radius:8px; font-size:14px; }
.rename-actions { display:flex; justify-content:flex-end; gap:10px; margin-top:18px; }
.btn-cancel { padding:9px 18px; border:1px solid #d1d5db; background:#fff; border-radius:8px; cursor:pointer; }
.btn-save { padding:9px 18px; border:none; background:#3b82f6; color:#fff; border-radius:8px; cursor:pointer; }
.btn-save:disabled { opacity:.6; cursor:not-allowed; }

.mobile-page-title, .mobile-select-btn, .mobile-batch-bar { display: none; }
@media (max-width: 768px) {
  .mobile-page-title { display: block; font-size: 22px; font-weight: 700; color: #111827; margin-bottom: 10px; }
  .action-bar { flex-direction: row; align-items: center; gap: 10px; margin-bottom: 10px; }
  .search-box { flex: 1; width: auto; }
  .batch-actions, .loading-indicator { display: none !important; }
  .mobile-select-btn {
    display: block; min-height: 44px; padding: 0 6px; border: none; background: none;
    color: #3b82f6; font-size: 15px; cursor: pointer; flex: 0 0 auto;
  }
  .images-grid { grid-template-columns: repeat(3, 1fr); gap: 2px; }
  .image-card { border-radius: 4px; box-shadow: none; }
  .image-container { height: auto; aspect-ratio: 1; }
  .image-info, .image-overlay, .delete-btn { display: none !important; }
  .select-checkbox { display: none; }
  .select-checkbox.in-select-mode { display: block; }
  .select-checkbox input { width: 20px; height: 20px; accent-color: #3b82f6; }
  .pagination .page-info { font-size: 13px; }
  .mobile-batch-bar {
    display: flex; position: fixed; left: 12px; right: 12px;
    bottom: calc(68px + env(safe-area-inset-bottom)); z-index: 21;
    align-items: center; gap: 14px; padding: 10px 16px;
    background: #fff; border-radius: 14px; box-shadow: 0 6px 24px rgba(0,0,0,.16);
    font-size: 14px; color: #374151;
  }
  .mobile-batch-bar span { flex: 1; }
  .mobile-batch-bar button { border: none; background: none; font-size: 15px; color: #3b82f6; cursor: pointer; min-height: 44px; }
  .mobile-batch-bar .bar-delete { color: #dc2626; font-weight: 600; }
  .mobile-batch-bar .bar-delete:disabled { color: #d1d5db; }
}
</style>
