<template>
  <PageLayout title="照片" description="按拍摄时间整理的时间线、回忆与智能相册" icon-class="fa fa-camera">
    <!-- 顶部入口：时间线 / 智能相册 / 重复图 -->
    <div class="photos-toolbar">
      <div class="view-tabs">
        <button type="button" :class="{ active: view === 'timeline' }" @click="showTimeline">
          <i class="fa fa-clock-o mr-1"></i>时间线
        </button>
        <button type="button" :class="{ active: view === 'duplicates' }" @click="showDuplicates">
          <i class="fa fa-copy mr-1"></i>重复图清理
        </button>
      </div>
      <form v-if="semanticAvailable" class="semantic-search" @submit.prevent="doSearch">
        <i class="fa fa-search search-icon"></i>
        <input
          v-model="searchQuery"
          type="search"
          placeholder="搜照片：海边的日落"
          :disabled="searching"
        />
        <button v-if="view === 'search'" type="button" class="search-clear" @click="clearSearch">
          <i class="fa fa-times"></i>
        </button>
        <button type="submit" class="search-btn" :disabled="searching || !searchQuery.trim()">
          <i v-if="searching" class="fa fa-spinner fa-spin"></i>
          <span v-else>搜索</span>
        </button>
      </form>
      <div v-if="loading" class="loading-indicator">
        <i class="fa fa-spinner fa-spin"></i> 加载中...
      </div>
    </div>

    <!-- 接口报错：明确提示不白屏 -->
    <div v-if="errorText" class="error-banner">
      <i class="fa fa-exclamation-circle mr-1"></i>{{ errorText }}
      <button type="button" class="retry-btn" @click="reload">重试</button>
    </div>

    <!-- 时间线视图 -->
    <template v-if="view === 'timeline'">
      <!-- 回忆横滑 -->
      <section v-if="memories.length" class="memories-section">
        <h2 class="section-title">回忆</h2>
        <div class="memories-scroll">
          <button
            v-for="memory in memories"
            :key="memory.key"
            type="button"
            class="memory-card"
            @click="openMemory(memory)"
          >
            <img v-if="memory.cover_url" :src="fixUrl(memory.cover_url)" :alt="memory.title" loading="lazy" />
            <div v-else class="memory-cover-empty"><i class="fa fa-picture-o"></i></div>
            <div class="memory-info">
              <div class="memory-title">{{ memory.title }}</div>
              <div class="memory-subtitle">
                {{ memory.subtitle || (memory.count != null ? `${memory.count} 张照片` : '') }}
              </div>
            </div>
          </button>
        </div>
      </section>

      <!-- 智能相册 chips -->
      <section v-if="albums.length" class="albums-section">
        <h2 class="section-title">智能相册</h2>
        <div class="album-chips">
          <button
            v-for="album in albums"
            :key="album.key"
            type="button"
            class="album-chip"
            @click="openAlbum(album)"
          >
            <img v-if="album.cover_url" :src="fixUrl(album.cover_url)" :alt="album.name" loading="lazy" />
            <i v-else class="fa fa-folder-o"></i>
            <span class="album-chip-name">{{ album.name }}</span>
            <span v-if="album.count != null" class="album-chip-count">{{ album.count }}</span>
          </button>
        </div>
      </section>

      <!-- 按日期分组网格 -->
      <div v-if="!loading && timelineImages.length === 0 && !errorText" class="empty-state">
        <i class="fa fa-camera empty-icon"></i>
        <p>暂无照片</p>
        <p class="empty-hint">上传图片后，这里会按拍摄时间自动整理成时间线。</p>
        <router-link to="/admin" class="upload-link">去上传</router-link>
      </div>

      <section v-for="group in groups" :key="group.date" class="date-group">
        <h3 class="date-title">{{ formatGroupDate(group.date) }}<span class="date-count">{{ group.images.length }} 张</span></h3>
        <div class="photo-grid">
          <div
            v-for="image in group.images"
            :key="image.id"
            class="photo-cell"
            :title="image.origin_name || ''"
            @click="openPreview(timelineImages, image)"
          >
            <img :src="thumbSrc(image)" :alt="image.origin_name || ''" loading="lazy" @error="onThumbError($event, image)" />
            <button v-if="semanticAvailable" type="button" class="similar-btn" title="找相似" @click.stop="findSimilar(image)">
              <i class="fa fa-clone"></i>
            </button>
          </div>
        </div>
      </section>

      <div v-if="hasMore" class="load-more">
        <button type="button" class="load-more-btn" :disabled="loadingMore" @click="loadMore">
          <i v-if="loadingMore" class="fa fa-spinner fa-spin mr-1"></i>
          {{ loadingMore ? '加载中...' : '加载更多' }}
        </button>
      </div>
    </template>

    <!-- 语义搜索 / 相似图结果 -->
    <template v-else-if="view === 'search'">
      <div class="detail-header">
        <button type="button" class="back-btn" @click="clearSearch">
          <i class="fa fa-arrow-left mr-1"></i>返回照片
        </button>
        <h2 class="detail-title">{{ searchTitle }}<span class="date-count">{{ searchResults.length }} 张</span></h2>
      </div>
      <div v-if="!searching && searchResults.length === 0 && !errorText" class="empty-state">
        <i class="fa fa-search empty-icon"></i>
        <p>没有找到相关照片</p>
        <p class="empty-hint">换个说法试试，或先在控制台为存量照片建立语义索引。</p>
      </div>
      <div class="photo-grid">
        <div
          v-for="image in searchResults"
          :key="image.id"
          class="photo-cell"
          :title="image.origin_name || ''"
          @click="openPreview(searchResults, image)"
        >
          <img :src="thumbSrc(image)" :alt="image.origin_name || ''" loading="lazy" @error="onThumbError($event, image)" />
          <span v-if="image.score != null" class="score-badge">{{ formatScore(image.score) }}</span>
          <button type="button" class="similar-btn" title="找相似" @click.stop="findSimilar(image)">
            <i class="fa fa-clone"></i>
          </button>
        </div>
      </div>
    </template>

    <!-- 相册 / 回忆详情视图 -->
    <template v-else-if="view === 'album'">
      <div class="detail-header">
        <button type="button" class="back-btn" @click="showTimeline">
          <i class="fa fa-arrow-left mr-1"></i>返回照片
        </button>
        <h2 class="detail-title">{{ detailTitle }}<span v-if="detailTotal != null" class="date-count">共 {{ detailTotal }} 张</span></h2>
      </div>
      <div v-if="!loading && detailImages.length === 0 && !errorText" class="empty-state">
        <p>这个相册里暂无照片</p>
      </div>
      <div class="photo-grid">
        <div
          v-for="image in detailImages"
          :key="image.id"
          class="photo-cell"
          :title="image.origin_name || ''"
          @click="openPreview(detailImages, image)"
        >
          <img :src="thumbSrc(image)" :alt="image.origin_name || ''" loading="lazy" @error="onThumbError($event, image)" />
          <button v-if="semanticAvailable" type="button" class="similar-btn" title="找相似" @click.stop="findSimilar(image)">
            <i class="fa fa-clone"></i>
          </button>
        </div>
      </div>
      <div v-if="detailHasMore" class="load-more">
        <button type="button" class="load-more-btn" :disabled="loadingMore" @click="loadMoreAlbum">
          <i v-if="loadingMore" class="fa fa-spinner fa-spin mr-1"></i>
          {{ loadingMore ? '加载中...' : '加载更多' }}
        </button>
      </div>
    </template>

    <!-- 重复图清理视图 -->
    <template v-else-if="view === 'duplicates'">
      <div class="dup-toolbar">
        <span class="dup-hint">以下图片内容相同或高度相似，勾选不需要的删除。</span>
        <button
          type="button"
          class="batch-delete-btn"
          :disabled="dupSelected.size === 0 || dupDeleting"
          @click="deleteSelectedDuplicates"
        >
          <i class="fa fa-trash mr-1"></i>删除选中（{{ dupSelected.size }}）
        </button>
      </div>
      <div v-if="!loading && duplicateGroups.length === 0 && !errorText" class="empty-state">
        <i class="fa fa-check-circle empty-icon"></i>
        <p>没有发现重复图片</p>
      </div>
      <section v-for="(group, gi) in duplicateGroups" :key="gi" class="date-group">
        <h3 class="date-title">第 {{ gi + 1 }} 组<span class="date-count">{{ group.images.length }} 张相似</span></h3>
        <div class="photo-grid">
          <div
            v-for="image in group.images"
            :key="image.id"
            class="photo-cell dup-cell"
            :class="{ selected: dupSelected.has(image.id) }"
            @click="openPreview(group.images, image)"
          >
            <img :src="thumbSrc(image)" :alt="image.origin_name || ''" loading="lazy" @error="onThumbError($event, image)" />
            <label class="select-checkbox" @click.stop>
              <input type="checkbox" :checked="dupSelected.has(image.id)" @change="toggleDupSelect(image.id)" />
            </label>
            <div v-if="image.origin_name" class="dup-name" :title="image.origin_name">{{ image.origin_name }}</div>
          </div>
        </div>
      </section>
    </template>

    <ImagePreviewModal
      v-if="preview.show"
      :url="preview.url"
      :name="preview.name"
      :has-prev="preview.index > 0"
      :has-next="preview.index < preview.list.length - 1"
      @close="preview.show = false"
      @prev="stepPreview(-1)"
      @next="stepPreview(1)"
    />
  </PageLayout>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { photoAPI, pluginAPI, imageAPI, type PhotoItem, type TimelineGroup, type PhotoMemory, type SmartAlbum, type DuplicateGroup } from '../../api'
import PageLayout from '../admin/PageLayout.vue'
import ImagePreviewModal from '../common/ImagePreviewModal.vue'
import { useMessage } from '../../composables/useMessage'
import { errorMessage } from '../../utils/request'

const { toast, confirm } = useMessage()

type View = 'timeline' | 'album' | 'duplicates' | 'search'
const view = ref<View>('timeline')
const loading = ref(false)
const loadingMore = ref(false)
const errorText = ref('')

const groups = ref<TimelineGroup[]>([])
const memories = ref<PhotoMemory[]>([])
const albums = ref<SmartAlbum[]>([])
const hasMore = ref(false)
const nextBefore = ref<number | undefined>(undefined)

const detailTitle = ref('')
const detailImages = ref<PhotoItem[]>([])
const detailTotal = ref<number | null>(null)
const detailAlbumKey = ref<string | null>(null)
const detailPage = ref(1)
const detailHasMore = computed(
  () => detailAlbumKey.value !== null && detailTotal.value !== null && detailImages.value.length < detailTotal.value
)

const duplicateGroups = ref<DuplicateGroup[]>([])
const dupSelected = ref<Set<number>>(new Set())
const dupDeleting = ref(false)

const preview = ref<{ show: boolean; url: string; name: string; list: PhotoItem[]; index: number }>({
  show: false,
  url: '',
  name: '',
  list: [],
  index: 0,
})

const timelineImages = computed(() => groups.value.flatMap((g) => g.images || []))

const fixUrl = (url?: string): string => (url ? url.replace(/\\/g, '/') : '')
const thumbSrc = (image: PhotoItem) => fixUrl(image.thumbnail_url || image.url || '')
const onThumbError = (e: Event, image: PhotoItem) => {
  const el = e.target as HTMLImageElement
  const original = fixUrl(image.url || '')
  if (original && el.src !== new URL(original, window.location.href).href) {
    el.src = original
  }
}

const formatGroupDate = (date: string) => {
  // 后端 date 可能是 2026-12-19 或 unix 秒，统一成中文日期；解析不了原样显示
  const num = Number(date)
  const d = Number.isFinite(num) && num > 0 ? new Date(num * 1000) : new Date(date)
  if (Number.isNaN(d.getTime())) return date
  const today = new Date()
  const sameDay = (a: Date, b: Date) =>
    a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate()
  const yesterday = new Date(today)
  yesterday.setDate(today.getDate() - 1)
  if (sameDay(d, today)) return '今天'
  if (sameDay(d, yesterday)) return '昨天'
  return d.getFullYear() === today.getFullYear()
    ? `${d.getMonth() + 1}月${d.getDate()}日`
    : `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日`
}

const normalizeImages = (list: any): PhotoItem[] =>
  Array.isArray(list) ? list.filter((i) => i && (i.url || i.thumbnail_url)) : []

async function loadTimeline() {
  loading.value = true
  errorText.value = ''
  try {
    // 三个接口独立降级：回忆/相册挂了不影响时间线
    const [timelineRes, memoriesRes, albumsRes] = await Promise.allSettled([
      photoAPI.timeline(100),
      photoAPI.memories(),
      photoAPI.smartAlbums(),
    ])
    if (timelineRes.status === 'fulfilled' && timelineRes.value.data?.status) {
      const data = timelineRes.value.data.data || ({} as any)
      groups.value = (Array.isArray(data.groups) ? data.groups : []).map((g: any) => ({
        date: String(g?.date ?? ''),
        images: normalizeImages(g?.images),
      }))
      hasMore.value = !!data.has_more
      nextBefore.value = data.next_before || undefined
    } else if (timelineRes.status === 'rejected') {
      errorText.value = `照片时间线加载失败：${errorMessage(timelineRes.reason, '接口暂不可用')}`
      groups.value = []
    } else {
      errorText.value = `照片时间线加载失败：${timelineRes.value.data?.message || '接口暂不可用'}`
      groups.value = []
    }
    if (memoriesRes.status === 'fulfilled' && memoriesRes.value.data?.status) {
      const list = memoriesRes.value.data.data?.memories
      memories.value = Array.isArray(list) ? list : []
    } else {
      memories.value = []
    }
    if (albumsRes.status === 'fulfilled' && albumsRes.value.data?.status) {
      const list = albumsRes.value.data.data?.albums
      albums.value = Array.isArray(list) ? list : []
    } else {
      albums.value = []
    }
  } finally {
    loading.value = false
  }
}

async function loadMore() {
  if (loadingMore.value || !hasMore.value) return
  loadingMore.value = true
  try {
    const res = await photoAPI.timeline(100, nextBefore.value)
    if (res.data?.status) {
      const data = res.data.data || ({} as any)
      const more: TimelineGroup[] = (Array.isArray(data.groups) ? data.groups : []).map((g: any) => ({
        date: String(g?.date ?? ''),
        images: normalizeImages(g?.images),
      }))
      // 同日期组合并，避免分页边界把同一天拆成两段
      for (const group of more) {
        const existing = groups.value.find((g) => g.date === group.date)
        if (existing) existing.images.push(...group.images)
        else groups.value.push(group)
      }
      hasMore.value = !!data.has_more
      nextBefore.value = data.next_before || undefined
    } else {
      toast.error(res.data?.message || '加载更多失败')
    }
  } catch (e: any) {
    toast.error(errorMessage(e, '加载更多失败'))
  } finally {
    loadingMore.value = false
  }
}

function showTimeline() {
  view.value = 'timeline'
  errorText.value = ''
}

async function openAlbum(album: SmartAlbum) {
  view.value = 'album'
  detailTitle.value = album.name
  detailAlbumKey.value = album.key
  detailImages.value = []
  detailTotal.value = album.count ?? null
  detailPage.value = 1
  errorText.value = ''
  loading.value = true
  try {
    const res = await photoAPI.smartAlbumImages(album.key, 1, 60)
    if (res.data?.status) {
      detailImages.value = normalizeImages(res.data.data?.images)
      detailTotal.value = res.data.data?.total ?? detailImages.value.length
    } else {
      errorText.value = `相册加载失败：${res.data?.message || '接口暂不可用'}`
    }
  } catch (e: any) {
    errorText.value = `相册加载失败：${errorMessage(e, '接口暂不可用')}`
  } finally {
    loading.value = false
  }
}

async function loadMoreAlbum() {
  if (!detailAlbumKey.value || loadingMore.value) return
  loadingMore.value = true
  try {
    const res = await photoAPI.smartAlbumImages(detailAlbumKey.value, detailPage.value + 1, 60)
    if (res.data?.status) {
      detailPage.value++
      detailImages.value.push(...normalizeImages(res.data.data?.images))
      detailTotal.value = res.data.data?.total ?? detailTotal.value
    } else {
      toast.error(res.data?.message || '加载更多失败')
    }
  } catch (e: any) {
    toast.error(errorMessage(e, '加载更多失败'))
  } finally {
    loadingMore.value = false
  }
}

function openMemory(memory: PhotoMemory) {
  view.value = 'album'
  detailTitle.value = memory.title
  detailAlbumKey.value = null
  detailImages.value = normalizeImages(memory.images)
  detailTotal.value = memory.count ?? detailImages.value.length
  errorText.value = detailImages.value.length === 0 ? '这段回忆暂无可显示的照片' : ''
}

async function showDuplicates() {
  view.value = 'duplicates'
  errorText.value = ''
  dupSelected.value = new Set()
  loading.value = true
  try {
    const res = await photoAPI.duplicates()
    if (res.data?.status) {
      const list = res.data.data?.groups
      duplicateGroups.value = (Array.isArray(list) ? list : [])
        .map((g: any) => ({ images: normalizeImages(g?.images), max_distance: g?.max_distance }))
        .filter((g) => g.images.length > 1)
    } else {
      errorText.value = `重复图加载失败：${res.data?.message || '接口暂不可用'}`
      duplicateGroups.value = []
    }
  } catch (e: any) {
    errorText.value = `重复图加载失败：${errorMessage(e, '接口暂不可用')}`
    duplicateGroups.value = []
  } finally {
    loading.value = false
  }
}

const toggleDupSelect = (id: number) => {
  const next = new Set(dupSelected.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  dupSelected.value = next
}

async function deleteSelectedDuplicates() {
  const ids = [...dupSelected.value]
  if (!ids.length || dupDeleting.value) return
  const confirmed = await confirm.danger(`确定要删除选中的 ${ids.length} 张图片吗？此操作不可恢复。`, '删除重复图')
  if (!confirmed) return
  dupDeleting.value = true
  try {
    const res = await imageAPI.batchDeleteImages(ids)
    if (res.data?.status) {
      const failed: number[] = res.data.data?.failed_ids || []
      toast.success(failed.length ? `已删除 ${ids.length - failed.length} 张，${failed.length} 张失败` : `已删除 ${ids.length} 张`)
      await showDuplicates()
    } else {
      toast.error(res.data?.message || '删除失败')
    }
  } catch (e: any) {
    toast.error(errorMessage(e, '删除失败'))
  } finally {
    dupDeleting.value = false
  }
}

function openPreview(list: PhotoItem[], image: PhotoItem) {
  const index = Math.max(0, list.findIndex((i) => i.id === image.id))
  preview.value = {
    show: true,
    url: fixUrl(image.url || image.thumbnail_url || ''),
    name: image.origin_name || '',
    list,
    index,
  }
}

function stepPreview(delta: number) {
  const next = preview.value.index + delta
  if (next < 0 || next >= preview.value.list.length) return
  const image = preview.value.list[next]
  preview.value = {
    ...preview.value,
    index: next,
    url: fixUrl(image.url || image.thumbnail_url || ''),
    name: image.origin_name || '',
  }
}

function reload() {
  if (view.value === 'search') clearSearch()
  else if (view.value === 'duplicates') showDuplicates()
  else if (view.value === 'album' && detailAlbumKey.value) {
    openAlbum({ key: detailAlbumKey.value, name: detailTitle.value })
  } else {
    view.value = 'timeline'
    loadTimeline()
  }
}

// ---- 语义搜索（插件可用才显示入口）----
const semanticAvailable = ref(false)
const searchQuery = ref('')
const searching = ref(false)
const searchResults = ref<PhotoItem[]>([])
const searchTitle = ref('')

async function checkSemanticCapability() {
  try {
    const res = await pluginAPI.capabilities()
    const caps = res.data?.data?.capabilities
    semanticAvailable.value =
      Array.isArray(caps) &&
      caps.some((c: any) => c?.plugin_id === 'semantic-search' && c?.capability === 'search')
  } catch {
    semanticAvailable.value = false
  }
}

const formatScore = (score: number) => `${Math.round(score * 100)}%`

async function doSearch() {
  const q = searchQuery.value.trim()
  if (!q || searching.value) return
  searching.value = true
  errorText.value = ''
  try {
    const res = await photoAPI.search(q, 60)
    if (res.data?.status) {
      searchResults.value = normalizeImages(res.data.data?.images)
      searchTitle.value = `“${q}”的搜索结果`
      view.value = 'search'
    } else {
      toast.error(res.data?.message || '搜索失败')
    }
  } catch (e: any) {
    if (e?.response?.data?.code === 'semantic_search_unavailable') {
      semanticAvailable.value = false
      toast.error('语义搜索插件未运行')
    } else {
      toast.error(errorMessage(e, '搜索失败'))
    }
  } finally {
    searching.value = false
  }
}

async function findSimilar(image: PhotoItem) {
  if (searching.value) return
  searching.value = true
  errorText.value = ''
  try {
    const res = await photoAPI.similar(image.id, 60)
    if (res.data?.status) {
      searchResults.value = normalizeImages(res.data.data?.images)
      searchTitle.value = '相似照片'
      searchQuery.value = ''
      view.value = 'search'
    } else {
      toast.error(res.data?.message || '查找相似照片失败')
    }
  } catch (e: any) {
    if (e?.response?.data?.code === 'semantic_search_unavailable') {
      semanticAvailable.value = false
      toast.error('语义搜索插件未运行')
    } else {
      toast.error(errorMessage(e, '查找相似照片失败'))
    }
  } finally {
    searching.value = false
  }
}

function clearSearch() {
  searchQuery.value = ''
  searchResults.value = []
  errorText.value = ''
  view.value = 'timeline'
}

onMounted(() => {
  loadTimeline()
  checkSemanticCapability()
})
</script>

<style scoped>
.photos-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  margin-bottom: 20px;
  flex-wrap: wrap;
}
.view-tabs {
  display: inline-flex;
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 4px;
  gap: 4px;
}
.view-tabs button {
  border: none;
  background: transparent;
  padding: 7px 16px;
  border-radius: 6px;
  font-size: 14px;
  color: #4b5563;
  cursor: pointer;
}
.view-tabs button.active {
  background: #eff6ff;
  color: #3b82f6;
  font-weight: 500;
}
.semantic-search {
  display: flex;
  align-items: center;
  gap: 6px;
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 4px 4px 4px 12px;
  flex: 1;
  max-width: 420px;
}
.semantic-search .search-icon {
  color: #9ca3af;
  font-size: 14px;
}
.semantic-search input {
  flex: 1;
  min-width: 0;
  border: none;
  outline: none;
  font-size: 14px;
  color: #374151;
  background: transparent;
}
.search-clear {
  border: none;
  background: transparent;
  color: #9ca3af;
  cursor: pointer;
  padding: 4px 6px;
}
.search-btn {
  border: none;
  background: #3b82f6;
  color: #fff;
  border-radius: 6px;
  padding: 7px 16px;
  font-size: 14px;
  cursor: pointer;
}
.search-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.score-badge {
  position: absolute;
  top: 8px;
  left: 8px;
  z-index: 2;
  background: rgba(0, 0, 0, 0.55);
  color: #fff;
  font-size: 12px;
  border-radius: 999px;
  padding: 2px 8px;
}
.similar-btn {
  position: absolute;
  top: 8px;
  right: 8px;
  z-index: 2;
  border: none;
  background: rgba(255, 255, 255, 0.9);
  color: #4b5563;
  border-radius: 6px;
  width: 28px;
  height: 28px;
  cursor: pointer;
  opacity: 0;
  transition: opacity 0.15s;
}
.photo-cell:hover .similar-btn {
  opacity: 1;
}
@media (hover: none) {
  .similar-btn {
    opacity: 0.85;
  }
}
.loading-indicator {
  display: flex;
  align-items: center;
  gap: 8px;
  color: #6b7280;
  font-size: 14px;
}
.error-banner {
  background: #fef2f2;
  border: 1px solid #fecaca;
  color: #b91c1c;
  border-radius: 8px;
  padding: 12px 16px;
  font-size: 14px;
  margin-bottom: 20px;
}
.retry-btn {
  margin-left: 12px;
  border: 1px solid #fecaca;
  background: #fff;
  color: #b91c1c;
  border-radius: 6px;
  padding: 3px 12px;
  cursor: pointer;
  font-size: 13px;
}
.section-title {
  font-size: 16px;
  font-weight: 600;
  color: #374151;
  margin: 0 0 12px;
}
.memories-section,
.albums-section {
  margin-bottom: 28px;
}
.memories-scroll {
  display: flex;
  gap: 16px;
  overflow-x: auto;
  padding-bottom: 8px;
  -webkit-overflow-scrolling: touch;
}
.memory-card {
  flex: 0 0 220px;
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  overflow: hidden;
  padding: 0;
  cursor: pointer;
  text-align: left;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05);
  transition: all 0.2s;
}
.memory-card:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.1);
}
.memory-card img,
.memory-cover-empty {
  width: 100%;
  height: 130px;
  object-fit: cover;
  display: block;
  background: #f3f4f6;
}
.memory-cover-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  color: #9ca3af;
  font-size: 28px;
}
.memory-info {
  padding: 10px 12px;
}
.memory-title {
  font-size: 14px;
  font-weight: 500;
  color: #374151;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.memory-subtitle {
  font-size: 12px;
  color: #6b7280;
  margin-top: 2px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.album-chips {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}
.album-chip {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 999px;
  padding: 5px 14px 5px 5px;
  cursor: pointer;
  font-size: 14px;
  color: #374151;
  transition: all 0.2s;
}
.album-chip:hover {
  border-color: #3b82f6;
  color: #3b82f6;
}
.album-chip img {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  object-fit: cover;
}
.album-chip i {
  width: 28px;
  height: 28px;
  border-radius: 50%;
  background: #f3f4f6;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #9ca3af;
}
.album-chip-count {
  font-size: 12px;
  color: #9ca3af;
}
.date-group {
  margin-bottom: 28px;
}
.date-title {
  font-size: 15px;
  font-weight: 600;
  color: #374151;
  margin: 0 0 12px;
}
.date-count {
  font-size: 12px;
  font-weight: 400;
  color: #9ca3af;
  margin-left: 8px;
}
.photo-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
  gap: 8px;
}
.photo-cell {
  position: relative;
  aspect-ratio: 1;
  border: none;
  padding: 0;
  border-radius: 6px;
  overflow: hidden;
  background: #f3f4f6;
  cursor: pointer;
}
.photo-cell img {
  width: 100%;
  height: 100%;
  object-fit: cover;
  display: block;
  transition: transform 0.2s;
}
.photo-cell:hover img {
  transform: scale(1.03);
}
.dup-cell.selected {
  outline: 2px solid #3b82f6;
  outline-offset: -2px;
}
.select-checkbox {
  position: absolute;
  top: 8px;
  left: 8px;
  z-index: 2;
  background: rgba(255, 255, 255, 0.9);
  border-radius: 6px;
  padding: 3px 5px;
  cursor: pointer;
}
.dup-name {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  background: rgba(0, 0, 0, 0.55);
  color: #fff;
  font-size: 12px;
  padding: 4px 8px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  text-align: left;
}
.detail-header {
  display: flex;
  align-items: center;
  gap: 16px;
  margin-bottom: 20px;
  flex-wrap: wrap;
}
.back-btn {
  border: 1px solid #d1d5db;
  background: #fff;
  border-radius: 8px;
  padding: 8px 16px;
  font-size: 14px;
  color: #374151;
  cursor: pointer;
}
.back-btn:hover {
  border-color: #3b82f6;
  color: #3b82f6;
}
.detail-title {
  font-size: 18px;
  font-weight: 600;
  color: #374151;
  margin: 0;
}
.dup-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 16px;
  margin-bottom: 20px;
  flex-wrap: wrap;
}
.dup-hint {
  font-size: 14px;
  color: #6b7280;
}
.batch-delete-btn {
  padding: 8px 16px;
  background: #fff;
  color: #dc2626;
  border: 1px solid #fecaca;
  border-radius: 8px;
  cursor: pointer;
  font-size: 14px;
}
.batch-delete-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.load-more {
  text-align: center;
  margin: 8px 0 24px;
}
.load-more-btn {
  padding: 9px 28px;
  background: #fff;
  border: 1px solid #d1d5db;
  border-radius: 8px;
  font-size: 14px;
  color: #374151;
  cursor: pointer;
}
.load-more-btn:hover:not(:disabled) {
  border-color: #3b82f6;
  color: #3b82f6;
}
.load-more-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}
.empty-state {
  text-align: center;
  color: #9ca3af;
  padding: 56px 16px;
}
.empty-icon {
  font-size: 40px;
  margin-bottom: 14px;
  display: block;
}
.empty-state p {
  margin: 4px 0;
  font-size: 15px;
  color: #6b7280;
}
.empty-hint {
  font-size: 13px !important;
  color: #9ca3af !important;
}
.upload-link {
  display: inline-block;
  margin-top: 16px;
  padding: 9px 24px;
  background: #3b82f6;
  color: #fff;
  border-radius: 8px;
  text-decoration: none;
  font-size: 14px;
}
.upload-link:hover {
  background: #2563eb;
}
@media (max-width: 768px) {
  /* 手机端照片网格固定 3 列，贴合相册习惯 */
  .photo-grid {
    grid-template-columns: repeat(3, 1fr);
    gap: 4px;
  }
  .memory-card {
    flex-basis: 160px;
  }
  .memory-card img,
  .memory-cover-empty {
    height: 100px;
  }
  .album-chips {
    flex-wrap: nowrap;
    overflow-x: auto;
    padding-bottom: 6px;
    -webkit-overflow-scrolling: touch;
  }
  .album-chip {
    flex: 0 0 auto;
  }
}
</style>
