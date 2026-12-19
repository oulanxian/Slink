<template>
  <PageLayout title="照片" description="按拍摄时间整理的时间线、回忆与智能相册" icon-class="fa fa-camera">
    <!-- 顶部入口：时间线 / 智能相册 / 重复图 -->
    <div class="photos-toolbar">
      <div class="mobile-page-title">照片</div>
      <div class="view-tabs">
        <button type="button" :class="{ active: view === 'timeline' }" @click="showTimeline">
          <i class="fa fa-clock-o mr-1"></i>时间线
        </button>
        <button
          v-if="faceAvailable"
          type="button"
          :class="{ active: view === 'persons' || (view === 'album' && detailKind === 'person') }"
          @click="showPersons"
        >
          <i class="fa fa-user-o mr-1"></i>人物
        </button>
        <button type="button" :class="{ active: view === 'duplicates' }" @click="showDuplicates">
          <i class="fa fa-copy mr-1"></i>重复图清理
        </button>
      </div>
      <label class="nsfw-toggle" title="默认隐藏被标记为敏感的照片">
        <input v-model="showNsfw" type="checkbox" @change="onToggleNsfw" />
        <span>显示敏感图</span>
      </label>
      <form v-if="semanticAvailable || ocrAvailable" class="semantic-search" @submit.prevent="doSearch">
        <div class="search-modes">
          <button
            v-if="semanticAvailable"
            type="button"
            :class="{ active: searchMode === 'semantic' }"
            @click="searchMode = 'semantic'"
          >语义</button>
          <button
            v-if="ocrAvailable"
            type="button"
            :class="{ active: searchMode === 'text' }"
            @click="searchMode = 'text'"
          >文字</button>
        </div>
        <i class="fa fa-search search-icon"></i>
        <input
          v-model="searchQuery"
          type="search"
          :placeholder="searchMode === 'text' ? '搜图中文字：发票' : '搜照片：海边的日落'"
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
      <!-- 自动标签 chips -->
      <section v-if="tags.length" class="albums-section">
        <h2 class="section-title">标签</h2>
        <div class="album-chips">
          <button
            v-for="item in tags"
            :key="item.tag"
            type="button"
            class="album-chip tag-chip"
            :class="{ active: detailKind === 'tag' && detailTag === item.tag }"
            @click="openTag(item.tag)"
          >
            <i class="fa fa-tag"></i>
            <span class="album-chip-name">{{ item.tag }}</span>
            <span v-if="item.count != null" class="album-chip-count">{{ item.count }}</span>
          </button>
        </div>
      </section>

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
            <span v-if="image.is_nsfw" class="nsfw-badge">敏感</span>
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
        <p class="empty-hint">{{ searchHint }}</p>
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
          <span v-if="image.is_nsfw" class="nsfw-badge">敏感</span>
          <div v-if="image.snippet" class="snippet-bar" :title="image.snippet">{{ image.snippet }}</div>
          <button v-if="semanticAvailable" type="button" class="similar-btn" title="找相似" @click.stop="findSimilar(image)">
            <i class="fa fa-clone"></i>
          </button>
        </div>
      </div>
    </template>

    <!-- 人物头像墙 -->
    <template v-else-if="view === 'persons'">
      <div v-if="!loading && persons.length === 0 && !errorText" class="empty-state">
        <i class="fa fa-user-o empty-icon"></i>
        <p>暂无人物</p>
        <p class="empty-hint">人脸识别完成后，这里会按人物整理照片。可在控制台为存量照片排队识别。</p>
      </div>
      <div class="persons-grid">
        <button
          v-for="person in persons"
          :key="person.id"
          type="button"
          class="person-card"
          @click="openPerson(person)"
        >
          <img v-if="person.cover_url" :src="fixUrl(person.cover_url)" :alt="person.name" loading="lazy" />
          <span v-else class="person-avatar-empty"><i class="fa fa-user"></i></span>
          <span class="person-name">{{ person.name || '未命名' }}</span>
          <span class="person-count">{{ person.count }} 张</span>
        </button>
      </div>
    </template>

    <!-- 相册 / 回忆 / 人物 / 标签详情视图 -->
    <template v-else-if="view === 'album'">
      <div class="detail-header">
        <button type="button" class="back-btn" @click="backFromDetail">
          <i class="fa fa-arrow-left mr-1"></i>{{ detailKind === 'person' ? '返回人物' : '返回照片' }}
        </button>
        <h2 class="detail-title">{{ detailTitle }}<span v-if="detailTotal != null" class="date-count">共 {{ detailTotal }} 张</span></h2>
        <template v-if="detailKind === 'person' && detailPerson">
          <form v-if="renaming" class="rename-form" @submit.prevent="saveRename">
            <input v-model="renameDraft" type="text" maxlength="50" placeholder="人物姓名" :disabled="renameSaving" />
            <button type="submit" class="rename-save" :disabled="renameSaving || !renameDraft.trim()">
              <i v-if="renameSaving" class="fa fa-spinner fa-spin"></i><span v-else>保存</span>
            </button>
            <button type="button" class="rename-cancel" :disabled="renameSaving" @click="renaming = false">取消</button>
          </form>
          <button v-else type="button" class="back-btn" @click="startRename">
            <i class="fa fa-pencil mr-1"></i>改名
          </button>
        </template>
      </div>
      <div v-if="!loading && detailImages.length === 0 && !errorText" class="empty-state">
        <p>这里暂无照片</p>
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
          <span v-if="image.is_nsfw" class="nsfw-badge">敏感</span>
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
      @close="closePreview"
      @prev="stepPreview(-1)"
      @next="stepPreview(1)"
    />

    <!-- 预览工具浮层：去水印 / 超分（按插件可用性显示） -->
    <Teleport to="body">
      <div
        v-if="preview.show && !inpaintMode && (dewatermarkAvailable || upscaleAvailable)"
        class="preview-tools"
      >
        <button
          v-if="dewatermarkAvailable"
          type="button"
          :disabled="!!processing"
          @click="enterInpaint"
        >
          <i class="fa fa-eraser mr-1"></i>去水印
        </button>
        <template v-if="upscaleAvailable">
          <button type="button" :disabled="!!processing" @click="runUpscale(2)">
            <i v-if="processing === 'upscale2'" class="fa fa-spinner fa-spin mr-1"></i>
            <i v-else class="fa fa-expand mr-1"></i>超分 2x
          </button>
          <button type="button" :disabled="!!processing" @click="runUpscale(4)">
            <i v-if="processing === 'upscale4'" class="fa fa-spinner fa-spin mr-1"></i>
            <i v-else class="fa fa-expand mr-1"></i>超分 4x
          </button>
        </template>
      </div>

      <!-- 去水印框选层：自建预览，框选层与图片实际显示矩形对齐 -->
      <div v-if="preview.show && inpaintMode" class="inpaint-overlay">
        <div class="inpaint-toolbar">
          <span class="inpaint-hint">拖拽框选要修复的水印区域（可框多个）</span>
          <div class="inpaint-actions">
            <button type="button" :disabled="!regions.length || !!processing" @click="regions = []">
              清除框选（{{ regions.length }}）
            </button>
            <button type="button" :disabled="!!processing" @click="exitInpaint">取消</button>
            <button
              type="button"
              class="inpaint-run"
              :disabled="!regions.length || !!processing"
              @click="runInpaint"
            >
              <i v-if="processing === 'inpaint'" class="fa fa-spinner fa-spin mr-1"></i>
              {{ processing === 'inpaint' ? '修复中...' : '执行修复' }}
            </button>
          </div>
        </div>
        <div ref="inpaintStage" class="inpaint-stage">
          <img
            ref="inpaintImg"
            :src="preview.url"
            :alt="preview.name"
            class="inpaint-image"
            draggable="false"
            @load="updateImgRect"
          />
          <div
            v-if="imgRect"
            class="inpaint-draw"
            :style="{
              left: imgRect.left + 'px',
              top: imgRect.top + 'px',
              width: imgRect.width + 'px',
              height: imgRect.height + 'px',
            }"
            @pointerdown="onDrawStart"
            @pointermove="onDrawMove"
            @pointerup="onDrawEnd"
            @pointercancel="onDrawEnd"
          >
            <div
              v-for="(region, i) in regions"
              :key="i"
              class="inpaint-region"
              :style="regionStyle(region)"
            >
              <button
                type="button"
                class="inpaint-region-remove"
                title="删除此框"
                @pointerdown.stop
                @click.stop="regions.splice(i, 1)"
              >
                <i class="fa fa-times"></i>
              </button>
            </div>
            <div v-if="draftRegion" class="inpaint-region draft" :style="regionStyle(draftRegion)"></div>
          </div>
        </div>
      </div>
    </Teleport>
  </PageLayout>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, nextTick, watch } from 'vue'
import {
  photoAPI,
  pluginAPI,
  imageAPI,
  type PhotoItem,
  type TimelineGroup,
  type PhotoMemory,
  type SmartAlbum,
  type DuplicateGroup,
  type PersonItem,
  type TagItem,
  type InpaintRegion,
} from '../../api'
import PageLayout from '../admin/PageLayout.vue'
import ImagePreviewModal from '../common/ImagePreviewModal.vue'
import { useMessage } from '../../composables/useMessage'
import { errorMessage } from '../../utils/request'

const { toast, confirm } = useMessage()

type View = 'timeline' | 'album' | 'duplicates' | 'search' | 'persons'
const view = ref<View>('timeline')
const loading = ref(false)
const loadingMore = ref(false)
const errorText = ref('')
/** 敏感图开关：默认隐藏，切换后重拉当前数据 */
const showNsfw = ref(false)
const nsfwOpts = () => ({ showNsfw: showNsfw.value })
let timelineStale = false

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
/** 详情来源：智能相册 / 回忆 / 人物 / 标签，共用同一套网格与分页 */
type DetailKind = 'album' | 'memory' | 'person' | 'tag' | null
const detailKind = ref<DetailKind>(null)
const detailPerson = ref<PersonItem | null>(null)
const detailTag = ref<string | null>(null)
const detailMemoryKey = ref<string | null>(null)
const detailHasMore = computed(
  () =>
    (detailKind.value === 'album' || detailKind.value === 'person' || detailKind.value === 'tag') &&
    detailTotal.value !== null &&
    detailImages.value.length < detailTotal.value
)

const persons = ref<PersonItem[]>([])
const tags = ref<TagItem[]>([])
const renaming = ref(false)
const renameDraft = ref('')
const renameSaving = ref(false)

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
      photoAPI.timeline(100, undefined, nsfwOpts()),
      photoAPI.memories(nsfwOpts()),
      photoAPI.smartAlbums(nsfwOpts()),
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
    const res = await photoAPI.timeline(100, nextBefore.value, nsfwOpts())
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
  if (timelineStale) {
    timelineStale = false
    loadTimeline()
  }
}

/** 按详情来源拉一页图片（相册/人物/标签共用） */
function fetchDetailPage(page: number) {
  if (detailKind.value === 'person' && detailPerson.value) {
    return photoAPI.personImages(detailPerson.value.id, page, 60, nsfwOpts())
  }
  if (detailKind.value === 'tag' && detailTag.value) {
    return photoAPI.tagImages(detailTag.value, page, 60, nsfwOpts())
  }
  return photoAPI.smartAlbumImages(detailAlbumKey.value || '', page, 60, nsfwOpts())
}

const detailLabel = () =>
  detailKind.value === 'person' ? '人物照片' : detailKind.value === 'tag' ? '标签照片' : '相册'

async function loadDetailFirstPage() {
  detailImages.value = []
  detailPage.value = 1
  errorText.value = ''
  loading.value = true
  try {
    const res = await fetchDetailPage(1)
    if (res.data?.status) {
      detailImages.value = normalizeImages(res.data.data?.images)
      detailTotal.value = res.data.data?.total ?? detailImages.value.length
    } else {
      errorText.value = `${detailLabel()}加载失败：${res.data?.message || '接口暂不可用'}`
    }
  } catch (e: any) {
    if (handlePluginUnavailable(e)) {
      errorText.value = `${detailLabel()}加载失败：对应插件未运行`
    } else {
      errorText.value = `${detailLabel()}加载失败：${errorMessage(e, '接口暂不可用')}`
    }
  } finally {
    loading.value = false
  }
}

function resetDetail(kind: DetailKind, title: string, total: number | null) {
  view.value = 'album'
  detailKind.value = kind
  detailTitle.value = title
  detailTotal.value = total
  detailAlbumKey.value = null
  detailPerson.value = null
  detailTag.value = null
  detailMemoryKey.value = null
  renaming.value = false
}

async function openAlbum(album: SmartAlbum) {
  resetDetail('album', album.name, album.count ?? null)
  detailAlbumKey.value = album.key
  await loadDetailFirstPage()
}

async function loadMoreAlbum() {
  if (loadingMore.value || !detailHasMore.value) return
  loadingMore.value = true
  try {
    const res = await fetchDetailPage(detailPage.value + 1)
    if (res.data?.status) {
      detailPage.value++
      detailImages.value.push(...normalizeImages(res.data.data?.images))
      detailTotal.value = res.data.data?.total ?? detailTotal.value
    } else {
      toast.error(res.data?.message || '加载更多失败')
    }
  } catch (e: any) {
    if (!handlePluginUnavailable(e)) toast.error(errorMessage(e, '加载更多失败'))
  } finally {
    loadingMore.value = false
  }
}

function openMemory(memory: PhotoMemory) {
  resetDetail('memory', memory.title, memory.count ?? null)
  detailMemoryKey.value = memory.key
  detailImages.value = normalizeImages(memory.images)
  detailTotal.value = memory.count ?? detailImages.value.length
  errorText.value = detailImages.value.length === 0 ? '这段回忆暂无可显示的照片' : ''
}

// ---- 人物（face-cluster 插件）----
async function loadPersons() {
  loading.value = true
  errorText.value = ''
  try {
    const res = await photoAPI.persons(nsfwOpts())
    if (res.data?.status) {
      const list = res.data.data?.persons
      persons.value = Array.isArray(list) ? list : []
    } else {
      errorText.value = `人物加载失败：${res.data?.message || '接口暂不可用'}`
      persons.value = []
    }
  } catch (e: any) {
    persons.value = []
    if (handlePluginUnavailable(e)) {
      errorText.value = '人脸识别插件未运行，人物入口已隐藏'
      view.value = 'timeline'
    } else {
      errorText.value = `人物加载失败：${errorMessage(e, '接口暂不可用')}`
    }
  } finally {
    loading.value = false
  }
}

function showPersons() {
  view.value = 'persons'
  loadPersons()
}

async function openPerson(person: PersonItem) {
  resetDetail('person', person.name || '未命名', person.count ?? null)
  detailPerson.value = person
  await loadDetailFirstPage()
}

function startRename() {
  renameDraft.value = detailPerson.value?.name || ''
  renaming.value = true
}

async function saveRename() {
  const person = detailPerson.value
  const name = renameDraft.value.trim()
  if (!person || !name || renameSaving.value) return
  renameSaving.value = true
  try {
    const res = await photoAPI.renamePerson(person.id, name)
    if (res.data?.status) {
      const saved = res.data.data?.name || name
      person.name = saved
      detailTitle.value = saved
      const inList = persons.value.find((p) => p.id === person.id)
      if (inList) inList.name = saved
      renaming.value = false
      toast.success('已改名')
    } else {
      toast.error(res.data?.message || '改名失败')
    }
  } catch (e: any) {
    if (!handlePluginUnavailable(e)) toast.error(errorMessage(e, '改名失败'))
  } finally {
    renameSaving.value = false
  }
}

function backFromDetail() {
  if (detailKind.value === 'person') {
    view.value = 'persons'
    errorText.value = ''
  } else {
    detailTag.value = null
    showTimeline()
  }
}

// ---- 自动标签（auto-tag 插件；已有标签数据时即使插件停了也显示 chips）----
async function loadTags() {
  try {
    const res = await photoAPI.tags(nsfwOpts())
    if (res.data?.status) {
      const list = res.data.data?.tags
      tags.value = Array.isArray(list) ? list.filter((t) => t?.tag) : []
    } else {
      tags.value = []
    }
  } catch (e: any) {
    // 后台拉取：503 只隐藏入口，不打扰用户
    if (isUnavailable(e)) tagAvailable.value = false
    tags.value = []
  }
}

async function openTag(tag: string) {
  if (detailKind.value === 'tag' && detailTag.value === tag && view.value === 'album') {
    backFromDetail()
    return
  }
  const item = tags.value.find((t) => t.tag === tag)
  resetDetail('tag', `#${tag}`, item?.count ?? null)
  detailTag.value = tag
  await loadDetailFirstPage()
}

async function showDuplicates() {
  view.value = 'duplicates'
  errorText.value = ''
  dupSelected.value = new Set()
  loading.value = true
  try {
    const res = await photoAPI.duplicates(nsfwOpts())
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
  exitInpaint()
  preview.value = {
    show: true,
    url: fixUrl(image.url || image.thumbnail_url || ''),
    name: image.origin_name || '',
    list,
    index,
  }
}

function closePreview() {
  exitInpaint()
  preview.value.show = false
}

function stepPreview(delta: number) {
  if (inpaintMode.value || processing.value) return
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

const previewImage = computed<PhotoItem | null>(() => preview.value.list[preview.value.index] || null)

function reload() {
  if (view.value === 'search') rerunSearch()
  else if (view.value === 'duplicates') showDuplicates()
  else if (view.value === 'persons') loadPersons()
  else if (view.value === 'album' && detailKind.value !== 'memory') loadDetailFirstPage()
  else {
    view.value = 'timeline'
    loadTimeline()
    loadTags()
  }
}

/** 敏感图开关切换：重拉当前视图，时间线不在当前视图时标记待刷新 */
async function onToggleNsfw() {
  timelineStale = true
  if (view.value === 'timeline') {
    timelineStale = false
    loadTimeline()
    loadTags()
  } else if (view.value === 'album') {
    if (detailKind.value === 'memory') {
      // 回忆图片来自 memories 接口，重新拉取对应一段
      try {
        const res = await photoAPI.memories(nsfwOpts())
        const list = res.data?.data?.memories
        if (Array.isArray(list)) {
          memories.value = list
          const memory = list.find((m: PhotoMemory) => m.key === detailMemoryKey.value)
          if (memory) {
            detailImages.value = normalizeImages(memory.images)
            detailTotal.value = memory.count ?? detailImages.value.length
          }
        }
      } catch {
        /* 保持现有列表 */
      }
    } else {
      loadDetailFirstPage()
    }
  } else if (view.value === 'search') {
    rerunSearch()
  } else if (view.value === 'persons') {
    loadPersons()
  } else if (view.value === 'duplicates') {
    showDuplicates()
  }
}

// ---- 插件能力（一次拉取，派生各入口可用性）----
const semanticAvailable = ref(false)
const faceAvailable = ref(false)
const tagAvailable = ref(false)
const ocrAvailable = ref(false)
const dewatermarkAvailable = ref(false)
const upscaleAvailable = ref(false)

async function checkCapabilities() {
  try {
    const res = await pluginAPI.capabilities()
    const caps = res.data?.data?.capabilities
    const has = (pluginId: string, capability: string) =>
      Array.isArray(caps) &&
      caps.some(
        (c: any) => c?.plugin_id === pluginId && c?.capability === capability && c?.available !== false
      )
    semanticAvailable.value = has('semantic-search', 'search')
    faceAvailable.value = has('face-cluster', 'persons') || has('face-cluster-insightface', 'persons')
    tagAvailable.value = has('auto-tag', 'tag')
    ocrAvailable.value = has('ocr', 'search_text')
    dewatermarkAvailable.value = has('dewatermark', 'inpaint')
    upscaleAvailable.value = has('upscale', 'upscale')
  } catch {
    semanticAvailable.value = false
    faceAvailable.value = false
    tagAvailable.value = false
    ocrAvailable.value = false
    dewatermarkAvailable.value = false
    upscaleAvailable.value = false
  }
  // 当前搜索模式不可用时切到可用的那个
  if (searchMode.value === 'semantic' && !semanticAvailable.value && ocrAvailable.value) {
    searchMode.value = 'text'
  } else if (searchMode.value === 'text' && !ocrAvailable.value && semanticAvailable.value) {
    searchMode.value = 'semantic'
  }
}

/** 接口 503 / *_unavailable：对应插件未装或未运行 */
function isUnavailable(e: any): boolean {
  return e?.response?.status === 503 || /unavailable/.test(String(e?.response?.data?.code || ''))
}

/**
 * 插件不可用时隐藏对应入口并提示；返回 true 表示已处理。
 * 按请求 URL 判断是哪个插件，判断不了时按 code 兜底。
 */
function handlePluginUnavailable(e: any): boolean {
  if (!isUnavailable(e)) return false
  const url = String(e?.config?.url || '')
  const code = String(e?.response?.data?.code || '')
  const match = (re: RegExp) => re.test(url) || re.test(code)
  let label = '对应插件'
  if (match(/persons|face/)) {
    faceAvailable.value = false
    label = '人脸识别插件'
  } else if (match(/tags|auto-tag|auto_tag/)) {
    tagAvailable.value = false
    label = '自动标签插件'
  } else if (match(/search_text|ocr/)) {
    ocrAvailable.value = false
    if (searchMode.value === 'text' && semanticAvailable.value) searchMode.value = 'semantic'
    label = 'OCR 文字识别插件'
  } else if (match(/inpaint|dewatermark/)) {
    dewatermarkAvailable.value = false
    label = '去水印插件'
  } else if (match(/upscale/)) {
    upscaleAvailable.value = false
    label = '超分辨率插件'
  } else if (match(/search|similar|semantic/)) {
    semanticAvailable.value = false
    if (searchMode.value === 'semantic' && ocrAvailable.value) searchMode.value = 'text'
    label = '语义搜索插件'
  }
  toast.error(`${label}未安装或未运行，入口已隐藏`)
  return true
}

// ---- 搜索：语义（semantic-search）/ 文字（ocr）----
const searchMode = ref<'semantic' | 'text'>('semantic')
const searchQuery = ref('')
const searching = ref(false)
const searchResults = ref<PhotoItem[]>([])
const searchTitle = ref('')
const searchHint = ref('换个说法试试，或先在控制台为存量照片建立索引。')
/** 最近一次搜索，用于敏感图开关切换/重试时重跑 */
const lastSearch = ref<
  | { kind: 'semantic' | 'text'; q: string }
  | { kind: 'similar'; imageId: number }
  | null
>(null)

const formatScore = (score: number) => `${Math.round(score * 100)}%`

async function runSearch(kind: 'semantic' | 'text', q: string) {
  if (searching.value) return
  searching.value = true
  errorText.value = ''
  try {
    const res =
      kind === 'text'
        ? await photoAPI.searchText(q, 60, nsfwOpts())
        : await photoAPI.search(q, 60, nsfwOpts())
    if (res.data?.status) {
      searchResults.value = normalizeImages(res.data.data?.images)
      searchTitle.value = kind === 'text' ? `“${q}”的文字搜索结果` : `“${q}”的搜索结果`
      searchHint.value =
        kind === 'text'
          ? '换个关键词试试，或先在控制台为存量照片做 OCR 文字识别。'
          : '换个说法试试，或先在控制台为存量照片建立语义索引。'
      lastSearch.value = { kind, q }
      view.value = 'search'
    } else {
      toast.error(res.data?.message || '搜索失败')
    }
  } catch (e: any) {
    if (!handlePluginUnavailable(e)) toast.error(errorMessage(e, '搜索失败'))
  } finally {
    searching.value = false
  }
}

function doSearch() {
  const q = searchQuery.value.trim()
  if (!q) return
  runSearch(searchMode.value, q)
}

async function findSimilar(image: PhotoItem) {
  if (searching.value) return
  searching.value = true
  errorText.value = ''
  try {
    const res = await photoAPI.similar(image.id, 60, nsfwOpts())
    if (res.data?.status) {
      searchResults.value = normalizeImages(res.data.data?.images)
      searchTitle.value = '相似照片'
      searchHint.value = '没有找到相似照片，或先在控制台为存量照片建立语义索引。'
      searchQuery.value = ''
      lastSearch.value = { kind: 'similar', imageId: image.id }
      view.value = 'search'
    } else {
      toast.error(res.data?.message || '查找相似照片失败')
    }
  } catch (e: any) {
    if (!handlePluginUnavailable(e)) toast.error(errorMessage(e, '查找相似照片失败'))
  } finally {
    searching.value = false
  }
}

function rerunSearch() {
  const last = lastSearch.value
  if (!last) {
    clearSearch()
    return
  }
  if (last.kind === 'similar') {
    findSimilar({ id: last.imageId, url: '' })
  } else {
    runSearch(last.kind, last.q)
  }
}

function clearSearch() {
  searchQuery.value = ''
  searchResults.value = []
  lastSearch.value = null
  errorText.value = ''
  showTimeline()
}

// ---- 预览工具：去水印框选 / 超分 ----
const processing = ref<'' | 'inpaint' | 'upscale2' | 'upscale4'>('')
const inpaintMode = ref(false)
const regions = ref<InpaintRegion[]>([])
const draftRegion = ref<InpaintRegion | null>(null)
const inpaintStage = ref<HTMLElement | null>(null)
const inpaintImg = ref<HTMLImageElement | null>(null)
/** 图片实际显示矩形（相对 stage），框选层与之对齐，坐标即归一化 */
const imgRect = ref<{ left: number; top: number; width: number; height: number } | null>(null)
let drawStart: { x: number; y: number } | null = null

function updateImgRect() {
  const stage = inpaintStage.value
  const img = inpaintImg.value
  if (!stage || !img) return
  const stageRect = stage.getBoundingClientRect()
  const elRect = img.getBoundingClientRect()
  // 按 object-fit: contain 计算图片内容在元素盒内的实际矩形
  let { left, top, width, height } = {
    left: elRect.left - stageRect.left,
    top: elRect.top - stageRect.top,
    width: elRect.width,
    height: elRect.height,
  }
  if (img.naturalWidth > 0 && img.naturalHeight > 0 && width > 0 && height > 0) {
    const scale = Math.min(width / img.naturalWidth, height / img.naturalHeight)
    const contentW = img.naturalWidth * scale
    const contentH = img.naturalHeight * scale
    left += (width - contentW) / 2
    top += (height - contentH) / 2
    width = contentW
    height = contentH
  }
  imgRect.value = { left, top, width, height }
}

async function enterInpaint() {
  if (!previewImage.value || processing.value) return
  regions.value = []
  draftRegion.value = null
  imgRect.value = null
  inpaintMode.value = true
  await nextTick()
  updateImgRect()
}

function exitInpaint() {
  inpaintMode.value = false
  regions.value = []
  draftRegion.value = null
  drawStart = null
}

const clamp01 = (v: number) => Math.min(1, Math.max(0, v))

function pointerPos(e: PointerEvent): { x: number; y: number } {
  const rect = (e.currentTarget as HTMLElement).getBoundingClientRect()
  return {
    x: clamp01((e.clientX - rect.left) / rect.width),
    y: clamp01((e.clientY - rect.top) / rect.height),
  }
}

function onDrawStart(e: PointerEvent) {
  if (processing.value) return
  e.preventDefault()
  ;(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)
  drawStart = pointerPos(e)
  draftRegion.value = { x: drawStart.x, y: drawStart.y, w: 0, h: 0 }
}

function onDrawMove(e: PointerEvent) {
  if (!drawStart) return
  const pos = pointerPos(e)
  draftRegion.value = {
    x: Math.min(drawStart.x, pos.x),
    y: Math.min(drawStart.y, pos.y),
    w: Math.abs(pos.x - drawStart.x),
    h: Math.abs(pos.y - drawStart.y),
  }
}

function onDrawEnd() {
  if (draftRegion.value && draftRegion.value.w > 0.01 && draftRegion.value.h > 0.01) {
    regions.value.push({ ...draftRegion.value })
  }
  draftRegion.value = null
  drawStart = null
}

const regionStyle = (region: InpaintRegion) => ({
  left: `${region.x * 100}%`,
  top: `${region.y * 100}%`,
  width: `${region.w * 100}%`,
  height: `${region.h * 100}%`,
})

/** 处理成功：新图插入当前预览列表并切过去看 */
function showProcessedImage(image: PhotoItem | undefined, successText: string) {
  const [normalized] = normalizeImages(image ? [image] : [])
  if (!normalized) {
    toast.success(successText)
    return
  }
  // 直接插入预览所用的列表：详情/搜索列表会同步多出这张新图
  preview.value.list.splice(preview.value.index + 1, 0, normalized)
  preview.value = {
    ...preview.value,
    index: preview.value.index + 1,
    url: fixUrl(normalized.url || normalized.thumbnail_url || ''),
    name: normalized.origin_name || '',
  }
  toast.success(successText)
}

async function runInpaint() {
  const image = previewImage.value
  if (!image || !regions.value.length || processing.value) return
  processing.value = 'inpaint'
  try {
    const res = await photoAPI.inpaint(image.id, regions.value)
    if (res.data?.status) {
      exitInpaint()
      showProcessedImage(res.data.data?.image, '修复完成，已存为新图')
    } else {
      toast.error(res.data?.message || '去水印失败')
    }
  } catch (e: any) {
    if (handlePluginUnavailable(e)) exitInpaint()
    else toast.error(errorMessage(e, '去水印失败'))
  } finally {
    processing.value = ''
  }
}

async function runUpscale(scale: 2 | 4) {
  const image = previewImage.value
  if (!image || processing.value) return
  processing.value = scale === 2 ? 'upscale2' : 'upscale4'
  try {
    const res = await photoAPI.upscale(image.id, scale)
    if (res.data?.status) {
      showProcessedImage(res.data.data?.image, `超分 ${scale}x 完成，已存为新图`)
    } else {
      toast.error(res.data?.message || '超分失败')
    }
  } catch (e: any) {
    if (!handlePluginUnavailable(e)) toast.error(errorMessage(e, '超分失败'))
  } finally {
    processing.value = ''
  }
}

// 框选模式下 Esc 只取消框选、方向键不切图（捕获阶段拦在预览 modal 之前）
function onKeydownCapture(e: KeyboardEvent) {
  if (!inpaintMode.value) return
  if (e.key === 'Escape') {
    e.preventDefault()
    e.stopPropagation()
    if (!processing.value) exitInpaint()
  } else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
    e.preventDefault()
    e.stopPropagation()
  }
}

function onWindowResize() {
  if (inpaintMode.value) updateImgRect()
}

watch(
  () => preview.value.show,
  (show) => {
    if (!show) exitInpaint()
  }
)

onMounted(() => {
  loadTimeline()
  checkCapabilities()
  loadTags()
  document.addEventListener('keydown', onKeydownCapture, true)
  window.addEventListener('resize', onWindowResize)
})

onUnmounted(() => {
  document.removeEventListener('keydown', onKeydownCapture, true)
  window.removeEventListener('resize', onWindowResize)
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

/* 敏感图开关 */
.nsfw-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 8px 12px;
  font-size: 14px;
  color: #4b5563;
  cursor: pointer;
  user-select: none;
}
.nsfw-toggle input {
  accent-color: #3b82f6;
  cursor: pointer;
}
.nsfw-badge {
  position: absolute;
  bottom: 8px;
  right: 8px;
  z-index: 2;
  background: rgba(220, 38, 38, 0.85);
  color: #fff;
  font-size: 12px;
  border-radius: 999px;
  padding: 2px 8px;
}
.snippet-bar {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 0;
  z-index: 1;
  background: rgba(0, 0, 0, 0.55);
  color: #fff;
  font-size: 12px;
  padding: 4px 8px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  text-align: left;
}

/* 搜索模式切换（语义/文字） */
.search-modes {
  display: inline-flex;
  background: #f3f4f6;
  border-radius: 6px;
  padding: 2px;
  gap: 2px;
  flex-shrink: 0;
}
.search-modes button {
  border: none;
  background: transparent;
  padding: 4px 10px;
  border-radius: 4px;
  font-size: 13px;
  color: #6b7280;
  cursor: pointer;
}
.search-modes button.active {
  background: #fff;
  color: #3b82f6;
  font-weight: 500;
  box-shadow: 0 1px 2px rgba(0, 0, 0, 0.08);
}

/* 标签 chips */
.tag-chip.active {
  border-color: #3b82f6;
  color: #3b82f6;
  background: #eff6ff;
}

/* 人物头像墙 */
.persons-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  gap: 16px;
}
.person-card {
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 20px 12px 16px;
  cursor: pointer;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05);
  transition: all 0.2s;
}
.person-card:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.1);
  border-color: #3b82f6;
}
.person-card img,
.person-avatar-empty {
  width: 72px;
  height: 72px;
  border-radius: 50%;
  object-fit: cover;
  background: #f3f4f6;
  margin-bottom: 8px;
}
.person-avatar-empty {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #9ca3af;
  font-size: 28px;
}
.person-name {
  font-size: 15px;
  font-weight: 500;
  color: #374151;
  max-width: 100%;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.person-count {
  font-size: 12px;
  color: #9ca3af;
}

/* 人物改名 */
.rename-form {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.rename-form input {
  border: 1px solid #d1d5db;
  border-radius: 8px;
  padding: 8px 12px;
  font-size: 14px;
  color: #374151;
  outline: none;
  width: 160px;
}
.rename-form input:focus {
  border-color: #3b82f6;
}
.rename-save {
  border: none;
  background: #3b82f6;
  color: #fff;
  border-radius: 8px;
  padding: 8px 16px;
  font-size: 14px;
  cursor: pointer;
}
.rename-save:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.rename-cancel {
  border: 1px solid #d1d5db;
  background: #fff;
  color: #374151;
  border-radius: 8px;
  padding: 8px 14px;
  font-size: 14px;
  cursor: pointer;
}

/* 预览工具浮层（Teleport 到 body，盖在预览 modal 之上） */
.preview-tools {
  position: fixed;
  left: 50%;
  bottom: 24px;
  transform: translateX(-50%);
  z-index: 2100;
  display: flex;
  gap: 8px;
  background: rgba(255, 255, 255, 0.95);
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 6px;
  box-shadow: 0 4px 16px rgba(0, 0, 0, 0.25);
}
.preview-tools button {
  border: none;
  background: transparent;
  color: #374151;
  border-radius: 6px;
  padding: 8px 14px;
  font-size: 14px;
  cursor: pointer;
  white-space: nowrap;
}
.preview-tools button:hover:not(:disabled) {
  background: #eff6ff;
  color: #3b82f6;
}
.preview-tools button:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

/* 去水印框选层 */
.inpaint-overlay {
  position: fixed;
  inset: 0;
  z-index: 2200;
  background: rgba(0, 0, 0, 0.88);
  display: flex;
  flex-direction: column;
}
.inpaint-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  flex-wrap: wrap;
  padding: 12px 20px;
  flex-shrink: 0;
}
.inpaint-hint {
  color: #e5e7eb;
  font-size: 14px;
}
.inpaint-actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.inpaint-actions button {
  border: 1px solid rgba(255, 255, 255, 0.35);
  background: rgba(255, 255, 255, 0.12);
  color: #fff;
  border-radius: 8px;
  padding: 8px 16px;
  font-size: 14px;
  cursor: pointer;
}
.inpaint-actions button:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.inpaint-actions .inpaint-run {
  background: #3b82f6;
  border-color: #3b82f6;
}
.inpaint-stage {
  position: relative;
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  padding: 0 24px 24px;
}
.inpaint-image {
  max-width: 92vw;
  max-height: calc(100vh - 140px);
  object-fit: contain;
  border-radius: 4px;
  background: #fff;
  user-select: none;
  -webkit-user-drag: none;
}
.inpaint-draw {
  position: absolute;
  cursor: crosshair;
  touch-action: none;
}
.inpaint-region {
  position: absolute;
  border: 2px solid #3b82f6;
  background: rgba(59, 130, 246, 0.25);
  box-sizing: border-box;
}
.inpaint-region.draft {
  border-style: dashed;
}
.inpaint-region-remove {
  position: absolute;
  top: -12px;
  right: -12px;
  width: 22px;
  height: 22px;
  border-radius: 50%;
  border: none;
  background: #3b82f6;
  color: #fff;
  font-size: 11px;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 0;
}
@media (max-width: 768px) {
  .persons-grid {
    grid-template-columns: repeat(3, 1fr);
    gap: 10px;
  }
  .person-card img,
  .person-avatar-empty {
    width: 56px;
    height: 56px;
  }
  .preview-tools {
    bottom: 16px;
    max-width: calc(100vw - 24px);
    overflow-x: auto;
  }
}

/* 移动端极简：只留搜索+chips+大图网格，管理控件隐藏 */
@media (max-width: 768px) {
  .photos-toolbar { gap: 8px; margin-bottom: 10px; }
  .view-tabs, .nsfw-toggle, .similar-btn { display: none !important; }
  .semantic-search { width: 100%; }
  .section-title { display: none; }
  .albums-section, .memories-section { margin-bottom: 10px; }
  .album-chips { flex-wrap: nowrap; overflow-x: auto; -webkit-overflow-scrolling: touch; padding-bottom: 4px; scrollbar-width: none; }
  .album-chips::-webkit-scrollbar { display: none; }
  .album-chip { flex: 0 0 auto; }
  .memories-scroll { gap: 8px; }
  .memory-card { flex-basis: 132px; }
  .memory-card img, .memory-cover-empty { height: 84px; }
  .date-group { margin-bottom: 14px; }
  .date-title { font-size: 14px; margin: 0 0 6px; }
  .date-count { display: none; }
  .photo-grid { grid-template-columns: repeat(3, 1fr); gap: 2px; }
  .photo-cell { border-radius: 4px; }
  .empty-state { padding: 56px 0; }
}

.mobile-page-title { display: none; }
@media (max-width: 768px) {
  .mobile-page-title { display: block; width: 100%; font-size: 22px; font-weight: 700; color: #111827; }
}
</style>
