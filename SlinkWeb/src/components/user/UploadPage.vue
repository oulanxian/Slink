<template>
  <div class="upload-page">
    <div class="upload-card">
      <div class="card-header">
        <div class="header-left">
          <div class="mobile-page-title">上传</div>
          <h2 class="text-xl font-bold text-neutral-800 mb-2 desktop-title">
            <i class="fa fa-cloud-upload mr-2 text-primary"></i>
            Image Upload
          </h2>
          <p class="text-neutral-600 text-sm">
            最大可上传 {{ maxFileSize }} 的图片，上传队列最多 {{ maxQueueSize }} 张，本站已托管 {{ totalImages }} 张图片。
          </p>
          <p v-if="watermarkEnabled" class="text-amber-600 text-xs mt-1">
            <i class="fa fa-tint mr-1"></i>上传策略已启用水印，上传时将按策略叠加水印（可在队列上方关闭；GIF 仅处理首帧、WebP 会转为 PNG）。
          </p>
        </div>
        <div class="header-right" v-show="!isMobile || showMore">
          <div class="strategy-selector">
            <label class="strategy-label">
              <i class="fa fa-database mr-2"></i>
              存储策略
            </label>
            <select v-model="selectedStrategy" class="strategy-select" @change="handleStrategyChange">
              <option
                v-for="strategy in availableStrategies"
                :key="strategy.id"
                :value="strategy.id"
              >
                {{ strategy.name }}
              </option>
            </select>
          </div>
        </div>
      </div>
      
      <div 
        ref="uploadArea"
        class="upload-area"
        :class="{ 'upload-area-active': isDragOver }"
        @dragenter.prevent="handleDragEnter"
        @dragover.prevent="handleDragOver"
        @dragleave.prevent="handleDragLeave"
        @drop.prevent="handleDrop"
        @click="triggerFileInput"
      >
        <div class="upload-icon">
          <i class="fa fa-cloud-upload text-5xl text-neutral-300"></i>
        </div>
        <h3 class="text-lg font-medium text-neutral-700 mb-2 upload-hint-desktop">拖拽文件到这里，支持多文件同时上传</h3>
        <h3 class="text-lg font-medium text-neutral-700 mb-2 upload-hint-mobile">点这里选照片</h3>
        <p class="text-neutral-500 text-sm upload-hint-desktop">点击选择文件，或将图片拖到此处</p>
        <input 
          ref="fileInput"
          type="file" 
          multiple 
          class="hidden" 
          @change="handleFileSelect"
          :accept="acceptAttr"
        />
      </div>

      <button v-if="isMobile" type="button" class="more-toggle" @click="showMore = !showMore">
        更多选项 <i class="fa" :class="showMore ? 'fa-angle-up' : 'fa-angle-down'"></i>
      </button>
      <!-- URL 上传区域 -->
      <div class="url-upload-section" v-show="!isMobile || showMore">
        <div class="url-upload-header">
          <h3 class="text-md font-medium text-neutral-700 mb-2">
            <i class="fa fa-link mr-2 text-primary"></i>
            从 URL 上传图片
          </h3>
        </div>
        <div class="url-upload-form">
          <input
            v-model="urlInput"
            type="text"
            placeholder="输入图片 URL，例如：https://example.com/image.jpg"
            class="url-input"
            @keyup.enter="handleUrlUpload"
          />
          <button
            class="url-upload-btn"
            @click="handleUrlUpload"
            :disabled="!urlInput || isUrlUploading"
          >
            <i class="fa" :class="isUrlUploading ? 'fa-spinner fa-spin' : 'fa-download'"></i>
            {{ isUrlUploading ? '上传中...' : '从 URL 上传' }}
          </button>
        </div>
        <p class="text-neutral-500 text-xs mt-2">
          支持直接从网络 URL 下载并上传图片
        </p>
      </div>

             <!-- 上传进度状态栏 -->
               <div v-if="uploadQueue.length > 0" class="upload-queue">
          <div class="queue-toolbar">
            <span class="queue-count">队列 {{ uploadQueue.length }} 张 · 等待 {{ waitingCount }} 张</span>
            <label v-if="watermarkEnabled" class="watermark-toggle" title="按上传策略的水印配置在浏览器端叠加水印后再上传">
              <input type="checkbox" v-model="applyWatermark" /> 应用水印
            </label>
            <button type="button" class="upload-all-btn" :disabled="waitingCount === 0" @click="uploadAll">
              <i class="fa fa-upload mr-1"></i>全部上传
            </button>
          </div>
          <div class="queue-list">
                                    <div 
               v-for="item in uploadQueue" 
               :key="item.id" 
               class="queue-item"
               :class="{ 'uploading': item.status === 'uploading' }"
               :style="item.status === 'uploading' ? { '--progress-width': item.progress + '%' } : {}"
             >
              <div class="item-content">
                <div class="item-preview">
                  <img
                    v-if="item.preview || item.result"
                    :src="item.preview || fixImageUrl(item.result?.links?.url)"
                    :alt="item.file.name"
                    class="preview-image"
                  >
                  <div v-else class="preview-placeholder">
                    <i class="fa fa-image"></i>
                  </div>
                </div>
                <div class="item-details">
                  <div class="item-name">{{ item.result ? item.result.origin_name : item.file.name }}</div>
                  <div class="item-actions">
                    <button
                        v-if="item.status === 'waiting'"
                        class="action-btn cancel-btn"
                        @click="removeFromQueue(item)"
                    >
                      <i class="fa fa-times"></i>
                      <span class="btn-text">取消</span>
                    </button>
                    <button
                        v-if="item.status === 'waiting'"
                        class="action-btn upload-btn"
                        @click="uploadFile(item)"
                    >
                      <i class="fa fa-upload"></i>
                      <span class="btn-text">上传</span>
                    </button>
                    <button
                        v-if="item.status === 'uploading'"
                        class="action-btn remove-btn"
                        @click="removeFromQueue(item)"
                    >
                      <i class="fa fa-times"></i>
                    </button>
                    <button
                        v-if="item.status === 'error'"
                        class="action-btn upload-btn"
                        @click="retryUpload(item)"
                    >
                      <i class="fa fa-refresh"></i>
                      <span class="btn-text">重试</span>
                    </button>
                    <button
                        v-if="item.status === 'error' || item.status"
                        class="action-btn cancel-btn"
                        @click="removeFromQueue(item)"
                    >
                      <i class="fa fa-times"></i>
                      <span class="btn-text">移除</span>
                    </button>
                  </div>
                  <div class="item-row">
                    <span class="status-text" :class="getStatusClass(item.status)">
                      {{ getStatusText(item.status) }}
                    </span>
                    <span v-if="item.status === 'error' && item.error" class="error-text" :title="item.error">
                      {{ item.error }}
                    </span>
                    <span class="item-size">
                      {{ item.result ? formatMBSize(item.result.size) : formatFileSize(item.file.size) }}
                    </span>

                  </div>
                </div>
                             </div>
             </div>
         </div>
       </div>

             <div v-if="isMobile && recentImages.length" class="recent-strip">
        <div class="recent-title">最近上传</div>
        <div class="recent-row">
          <img v-for="image in recentImages" :key="image.id" :src="fixImageUrl(image.links?.thumbnail_url || image.links?.url)" :alt="image.origin_name" @click="copyRecent(image)" />
        </div>
      </div>
      <!-- 链接生成区域 -->
               <div v-if="uploadedImages.length > 0" class="link-generator">
          <div class="tab-container">
           <div class="tab-header">
             <button 
               v-for="tab in linkTabs" 
               :key="tab.key"
               class="tab-btn"
               :class="{ 'tab-active': activeTab === tab.key }"
               @click="activeTab = tab.key"
             >
               {{ tab.label }}
             </button>
           </div>
           <div class="tab-content">
             <div class="images-links-list">
               <div 
                 v-for="(image, index) in uploadedImages" 
                 :key="image.id" 
                 class="image-link-item"
               >
                 <div class="link-display">
                   <input 
                     :value="getImageLink(image, index)" 
                     readonly 
                     class="link-input"
                     :ref="`linkInput${index}`"
                   >
                   <button class="copy-btn" @click="copyImageLink(index)">
                     <i class="fa fa-copy"></i>
                   </button>
                 </div>
               </div>
             </div>
           </div>
         </div>
       </div>
      
      <!-- 上传须知 -->
      <div class="upload-notice" v-show="!isMobile || showMore">
        <h4 class="font-medium text-sm mb-3 flex items-center">
          <i class="fa fa-exclamation-triangle mr-2 text-orange-500"></i>
          上传须知
        </h4>
        <ul class="space-y-2 text-neutral-600 text-xs">
          <li class="flex items-start">
            <i class="fa fa-check-circle text-green-500 mt-0.5 mr-2"></i>
            <span>支持格式：{{ acceptedSuffixesText }}</span>
          </li>
          <li class="flex items-start">
            <i class="fa fa-clock-o text-orange-500 mt-0.5 mr-2"></i>
            <span>单文件最大支持 {{ maxFileSize }}，总上传限制 {{ maxQueueSize }} 张</span>
          </li>
          <li class="flex items-start">
            <i class="fa fa-ban text-red-500 mt-0.5 mr-2"></i>
            <span>请勿上传违反法律法规的内容，我们保留追究责任的权利</span>
          </li>
        </ul>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { userAPI, imageAPI } from '../../api'
import { useMessage } from '../../composables/useMessage'
import { usePendingUploadStore } from '../../stores/pending-upload'
import { watermarkedFileFromPolicy, type GroupPolicyLike } from '../../utils/watermarkCanvas'
import { copyText } from '../../utils/copy'
import { errorMessage } from '../../utils/request'
import { useUserStore } from '../../stores/user'

const { toast } = useMessage()
const isMobile = ref(false)
const showMore = ref(false)
const recentImages = ref<any[]>([])
const copyRecent = async (image: any) => { await copyText(fixImageUrl(image.links?.url || '')); toast.success('链接已复制') }
const userStore = useUserStore()
const pendingUploadStore = usePendingUploadStore()

const isDragOver = ref(false)
let dragCounter = 0
const uploadArea = ref<HTMLElement>()
const fileInput = ref<HTMLInputElement>()

const urlInput = ref('')
const isUrlUploading = ref(false)

const userConfig = ref({
  default_permission: 0,
  default_strategy: 1,
  is_auto_clear_preview: 0,
  pasted_action: 1
})

const availableStrategies = ref<Array<{id: number, name: string, introduction: string}>>([])
const selectedStrategy = ref<number>(1)

// 上传策略（/api/image/config）：大小/后缀/并发/水印均以服务端为准
interface UploadPolicy extends GroupPolicyLike {
  maximum_file_size?: number // KB
  concurrent_upload_num?: number
  accepted_file_suffixes?: string[]
}
const policy = ref<UploadPolicy | null>(null)
const applyWatermark = ref(true)
const watermarkEnabled = computed(() => !!policy.value?.is_enable_watermark)
// 与后端 model.DefaultUploadFileSizeKB 一致：策略为 0/未配置时后端回退 15120KB，不是「不限」
const FALLBACK_MAX_FILE_KB = 15120
const maxFileBytes = computed(() => {
  const kb = Number(policy.value?.maximum_file_size) || 0
  return (kb > 0 ? kb : FALLBACK_MAX_FILE_KB) * 1024
})
const maxFileSize = computed(() => formatFileSize(maxFileBytes.value))
const acceptedSuffixes = computed(() =>
  (policy.value?.accepted_file_suffixes?.length
    ? policy.value.accepted_file_suffixes
    : ['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp']
  ).map((x) => String(x).toLowerCase().replace(/^\./, ''))
)
const acceptedSuffixesText = computed(() => acceptedSuffixes.value.map((x) => x.toUpperCase()).join('、'))
const acceptAttr = computed(() => acceptedSuffixes.value.map((x) => `.${x}`).join(','))
const maxQueueSize = 50
const maxConcurrent = computed(() => {
  const n = Number(policy.value?.concurrent_upload_num) || 3
  return Math.min(5, Math.max(1, n))
})

interface QueueItem {
  id: string
  file: File
  preview: string | null
  status: 'waiting' | 'uploading' | 'success' | 'error'
  progress: number
  result?: any
  error?: string
  controller?: AbortController
}
const uploadQueue = ref<QueueItem[]>([])
const uploadedImages = ref<any[]>([])
const waitingCount = computed(() => uploadQueue.value.filter((i) => i.status === 'waiting').length)

const activeTab = ref('url')
const linkTabs = [
  { key: 'url', label: 'URL' },
  { key: 'html', label: 'HTML' },
  { key: 'bbcode', label: 'BBCode' },
  { key: 'markdown', label: 'Markdown' },
  { key: 'markdown-link', label: 'Markdown with link' },
  { key: 'thumbnail', label: 'Thumbnail url' }
]

const totalImages = ref(0)

onMounted(async () => {
  isMobile.value = window.innerWidth < 768
  if (isMobile.value) imageAPI.getImageList(1, 12).then(r => { if (r.data.status) recentImages.value = Array.isArray(r.data.data) ? r.data.data : [] }).catch(() => {})
  window.addEventListener('resize', () => { isMobile.value = window.innerWidth < 768 })
  userStore.getSystemInfo().catch(() => {})
  await Promise.all([loadUserConfigAndStrategies(), loadPolicy(), loadTotalImages()])
  const fromHome = pendingUploadStore.takeFiles()
  if (fromHome.length) addFilesToQueue(fromHome)
  document.addEventListener('paste', handlePaste)
})

onUnmounted(() => {
  document.removeEventListener('paste', handlePaste)
  for (const item of uploadQueue.value) {
    item.controller?.abort()
    if (item.preview) URL.revokeObjectURL(item.preview)
  }
})

const loadUserConfigAndStrategies = async () => {
  try {
    const response = await userAPI.getUserInfo()
    if (response.data?.status) {
      const data = response.data.data
      if (data.config) {
        userConfig.value = data.config
        selectedStrategy.value = data.config.default_strategy || 1
      }
      if (Array.isArray(data.strategies)) {
        availableStrategies.value = data.strategies.map((s: any) => ({
          id: s.id,
          name: s.name,
          introduction: s.introduction || ''
        }))
        // 默认策略可能已被删除/未分配给当前用户：不在可用列表里就选第一个可用的，
        // 避免下拉空白却仍提交旧 ID 反复失败
        if (!availableStrategies.value.some((s) => s.id === selectedStrategy.value)) {
          selectedStrategy.value = availableStrategies.value[0]?.id ?? selectedStrategy.value
        }
      }
    }
  } catch {
    toast.warning('加载用户配置失败，将使用默认策略')
  }
}

const loadPolicy = async () => {
  try {
    const res = await imageAPI.getUploadGroupConfig()
    if (res.data?.status && res.data.data) policy.value = res.data.data as UploadPolicy
  } catch {
    // 策略读不到时用内置默认值，服务端仍会做最终校验
  }
}

const handleStrategyChange = () => {}

const loadTotalImages = async () => {
  try {
    const response = await userAPI.getDashboardData()
    if (response.data?.status && response.data.data?.dashboard) {
      totalImages.value = Number(response.data.data.dashboard.image_count) || 0
    }
  } catch {
    totalImages.value = 0
  }
}

const handleDragEnter = (e: DragEvent) => {
  e.preventDefault()
  dragCounter++
  isDragOver.value = true
}
const handleDragOver = (e: DragEvent) => {
  e.preventDefault()
  isDragOver.value = true
}
const handleDragLeave = (e: DragEvent) => {
  e.preventDefault()
  dragCounter = Math.max(0, dragCounter - 1)
  if (dragCounter === 0) isDragOver.value = false
}
const handleDrop = (e: DragEvent) => {
  e.preventDefault()
  dragCounter = 0
  isDragOver.value = false
  const files = e.dataTransfer?.files
  if (files?.length) addFilesToQueue(Array.from(files))
  else toast.warning('没有可上传的文件（拖拽文件夹不受支持）')
}

const triggerFileInput = () => fileInput.value?.click()

const handleFileSelect = (event: Event) => {
  const target = event.target as HTMLInputElement
  if (target.files?.length) addFilesToQueue(Array.from(target.files))
  target.value = ''
}

const handlePaste = (event: ClipboardEvent) => {
  const items = event.clipboardData?.items
  if (!items) return
  const files: File[] = []
  for (let i = 0; i < items.length; i++) {
    if (items[i].type.startsWith('image/')) {
      const file = items[i].getAsFile()
      if (file) files.push(file)
    }
  }
  if (!files.length) return
  // 按本次新增的 item id 自动上传，避免同名 image.png 误传队列里的旧文件
  const addedIds = addFilesToQueue(files)
  // pasted_action 约定: 1=直接上传 0=等待上传
  if (userConfig.value.pasted_action === 1) {
    for (const item of uploadQueue.value) {
      if (addedIds.includes(item.id) && item.status === 'waiting') void uploadFile(item)
    }
  }
}

const handleUrlUpload = async () => {
  if (!urlInput.value || isUrlUploading.value) return
  try {
    new URL(urlInput.value)
  } catch {
    toast.warning('请输入有效的 URL 地址')
    return
  }
  isUrlUploading.value = true
  try {
    const response = await imageAPI.uploadFromUrl({
      url: urlInput.value,
      strategy_id: selectedStrategy.value
    })
    if (response.data.status) {
      uploadedImages.value.unshift(response.data.data)
      urlInput.value = ''
      toast.success('从 URL 上传成功！')
      void loadTotalImages()
      userStore.bumpUsage()
    } else {
      toast.error(`上传失败：${response.data.message || '未知错误'}`)
    }
  } catch (error: any) {
    toast.error(`上传失败：${errorMessage(error, '网络错误')}`)
  } finally {
    isUrlUploading.value = false
  }
}

/** 校验并入队，返回本次新增的 item id；被拒文件逐个说明原因，不静默丢弃 */
const addFilesToQueue = (files: File[]): string[] => {
  const addedIds: string[] = []
  const rejected: string[] = []
  for (const file of files) {
    const ext = (file.name.split('.').pop() || '').toLowerCase()
    if (!file.type.startsWith('image/') && !acceptedSuffixes.value.includes(ext)) {
      rejected.push(`${file.name}（不是图片）`)
      continue
    }
    if (ext && !acceptedSuffixes.value.includes(ext)) {
      rejected.push(`${file.name}（不支持 .${ext}，支持 ${acceptedSuffixesText.value}）`)
      continue
    }
    if (maxFileBytes.value > 0 && file.size > maxFileBytes.value) {
      rejected.push(`${file.name}（${formatFileSize(file.size)}，超过上限 ${maxFileSize.value}）`)
      continue
    }
    if (uploadQueue.value.length >= maxQueueSize) {
      rejected.push(`${file.name}（队列已满，最多 ${maxQueueSize} 张）`)
      continue
    }
    const id = `${Date.now()}-${Math.random().toString(36).slice(2, 11)}`
    uploadQueue.value.push({
      id,
      file,
      preview: URL.createObjectURL(file),
      status: 'waiting',
      progress: 0
    })
    addedIds.push(id)
  }
  if (rejected.length) {
    toast.warning(`已跳过 ${rejected.length} 个文件：${rejected.slice(0, 3).join('；')}${rejected.length > 3 ? '…' : ''}`)
  }
  return addedIds
}

// 并发信号量：同时上传不超过 maxConcurrent（策略值，封顶 5）
let activeUploads = 0
const slotWaiters: Array<() => void> = []
function acquireSlot(signal: AbortSignal): Promise<void> {
  if (signal.aborted) return Promise.reject(new DOMException('Aborted', 'AbortError'))
  if (activeUploads < maxConcurrent.value) {
    activeUploads++
    return Promise.resolve()
  }
  return new Promise((resolve, reject) => {
    const onAbort = () => {
      const i = slotWaiters.indexOf(waiter)
      if (i >= 0) slotWaiters.splice(i, 1)
      reject(new DOMException('Aborted', 'AbortError'))
    }
    const waiter = () => {
      signal.removeEventListener('abort', onAbort)
      activeUploads++
      resolve()
    }
    signal.addEventListener('abort', onAbort, { once: true })
    slotWaiters.push(waiter)
  })
}
function releaseSlot() {
  activeUploads = Math.max(0, activeUploads - 1)
  slotWaiters.shift()?.()
}

const uploadFile = async (item: QueueItem) => {
  if (item.status !== 'waiting') return
  const controller = new AbortController()
  item.controller = controller
  item.progress = 0
  let slotHeld = false
  try {
    await acquireSlot(controller.signal)
    slotHeld = true
    if (controller.signal.aborted) return
    item.status = 'uploading'

    let fileToUpload = item.file
    if (watermarkEnabled.value && applyWatermark.value && policy.value) {
      // 水印失败要明确报错，不能静默上传原图冒充已加水印
      fileToUpload = await watermarkedFileFromPolicy(item.file, policy.value, undefined, userStore.siteName)
      if (maxFileBytes.value > 0 && fileToUpload.size > maxFileBytes.value) {
        throw new Error(`加水印后 ${formatFileSize(fileToUpload.size)}，超过上限 ${maxFileSize.value}（WebP/GIF 转 PNG 会变大）`)
      }
    }

    const response = await imageAPI.uploadImage(
      fileToUpload,
      (progress) => { item.progress = progress },
      selectedStrategy.value,
      controller.signal
    )
    if (!uploadQueue.value.some((i) => i.id === item.id)) return // 已被移除/取消
    if (response.data.status) {
      item.status = 'success'
      item.result = response.data.data
      uploadedImages.value.push(response.data.data)
      toast.success(`图片 "${response.data.data.origin_name}" 上传成功！`)
      void loadTotalImages()
      userStore.bumpUsage()
      if (userConfig.value.is_auto_clear_preview === 1 && item.preview) {
        URL.revokeObjectURL(item.preview)
        item.preview = null
      }
    } else {
      item.status = 'error'
      item.error = response.data.message || '上传失败'
      toast.error(item.error)
    }
  } catch (error: any) {
    if (error?.name === 'AbortError' || error?.code === 'ERR_CANCELED' || controller.signal.aborted) {
      // 用户取消：不报错、不入库
      if (uploadQueue.value.some((i) => i.id === item.id)) {
        item.status = 'waiting'
        item.progress = 0
      }
      return
    }
    item.status = 'error'
    item.error = errorMessage(error, '上传失败，请重试')
    toast.error(item.error)
  } finally {
    if (slotHeld) releaseSlot()
    if (item.controller === controller) item.controller = undefined
  }
}

const uploadAll = () => {
  const waiting = uploadQueue.value.filter((i) => i.status === 'waiting')
  if (!waiting.length) return
  for (const item of waiting) void uploadFile(item)
}

const retryUpload = (item: QueueItem) => {
  if (item.status !== 'error') return
  item.error = undefined
  item.progress = 0
  item.status = 'waiting'
  void uploadFile(item)
}

const removeFromQueue = (item: QueueItem) => {
  const index = uploadQueue.value.findIndex((i) => i.id === item.id)
  if (index < 0) return
  item.controller?.abort() // 真取消进行中的上传
  if (item.preview) URL.revokeObjectURL(item.preview)
  uploadQueue.value.splice(index, 1)
}

const formatFileSize = (bytes: number) => {
  if (!bytes) return '0 Bytes'
  const k = 1024
  const sizes = ['Bytes', 'KB', 'MB', 'GB']
  const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
  return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
}

const formatMBSize = (mb: number) => {
  if (mb < 1) return (mb * 1024).toFixed(2) + ' KB'
  return mb.toFixed(2) + ' MB'
}

const fixImageUrl = (url?: string): string => (url ? url.replace(/\\/g, '/') : '')

const getStatusClass = (status: string) => {
  switch (status) {
    case 'success': return 'status-success'
    case 'error': return 'status-error'
    case 'uploading': return 'status-uploading'
    default: return 'status-waiting'
  }
}

const getStatusText = (status: string) => {
  switch (status) {
    case 'success': return '上传成功'
    case 'error': return '上传失败'
    case 'uploading': return '上传中...'
    default: return '等待上传'
  }
}

// 链接生成：文件名/URL 一律转义，避免引号、括号等注入 HTML/Markdown
const escapeHtml = (s: string) =>
  s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
const escapeMarkdownText = (s: string) => s.replace(/([\\[\]])/g, '\\$1')
const encodeUrl = (u: string) => {
  try {
    return encodeURI(u)
  } catch {
    return u
  }
}

const getImageLink = (image: any, _index?: number) => {
  const url = encodeUrl(fixImageUrl(image.links?.url || image.url || ''))
  const name = String(image.origin_name || image.original_name || 'image')
  switch (activeTab.value) {
    case 'html':
      return `<img src="${escapeHtml(url)}" alt="${escapeHtml(name)}" title="${escapeHtml(name)}" />`
    case 'bbcode':
      return `[img]${url}[/img]`
    case 'markdown':
      return `![${escapeMarkdownText(name)}](${url})`
    case 'markdown-link':
      return `[![${escapeMarkdownText(name)}](${url})](${url})`
    case 'thumbnail':
      // 后端可能不再提供 thumbnail_url，缺失时回退原图链接
      return encodeUrl(fixImageUrl(image.links?.thumbnail_url || url))
    default:
      return url
  }
}

const copyImageLink = async (index: number) => {
  const image = uploadedImages.value[index]
  if (!image) return
  const link = getImageLink(image, index)
  try {
    await copyText(link)
    toast.success(`图片 "${image.origin_name}" 的链接已复制到剪贴板！`)
  } catch {
    toast.error('复制失败，请选中链接手动复制')
  }
}
</script>


<style scoped>
.upload-page {
  max-width: 1200px;
  margin: 0 auto;
  padding: 0 20px;
}

.upload-card {
  background-color: #fff;
  border-radius: 12px;
  padding: 32px;
  box-shadow: 0 1px 3px rgba(0,0,0,0.05);
}

.card-header {
  margin-bottom: 24px;
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 24px;
}

.header-left {
  flex: 1;
}

.header-right {
  flex-shrink: 0;
}

.strategy-selector {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 200px;
}

.strategy-label {
  font-size: 14px;
  font-weight: 500;
  color: #374151;
  display: flex;
  align-items: center;
}

.strategy-select {
  padding: 8px 12px;
  border: 1px solid #d1d5db;
  border-radius: 6px;
  font-size: 14px;
  background-color: white;
  color: #374151;
  cursor: pointer;
  transition: all 0.2s ease;
}

.strategy-select:hover {
  border-color: #3b82f6;
}

.strategy-select:focus {
  outline: none;
  border-color: #3b82f6;
  box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
}

.upload-area {
  border: 2px dashed #d1d5db;
  border-radius: 8px;
  padding: 80px 32px;
  text-align: center;
  cursor: pointer;
  transition: all 0.3s ease;
  background-color: #fafafa;
}

.upload-area:hover {
  border-color: #3b82f6;
  background-color: #f0f9ff;
}

.upload-area-active {
  border-color: #3b82f6;
  background-color: #eff6ff;
}

.upload-icon {
  margin-bottom: 16px;
}

.upload-icon i {
  transition: transform 0.3s ease;
}

.upload-area:hover .upload-icon i {
  transform: scale(1.1);
  color: #3b82f6;
}

/* URL 上传区域样式 */
.url-upload-section {
  margin-top: 24px;
  padding: 20px;
  background-color: #f8f9fa;
  border-radius: 8px;
  border: 1px solid #e5e7eb;
}

.url-upload-header {
  margin-bottom: 12px;
}

.url-upload-form {
  display: flex;
  gap: 12px;
}

.url-input {
  flex: 1;
  padding: 10px 16px;
  border: 1px solid #d1d5db;
  border-radius: 6px;
  font-size: 14px;
  transition: all 0.2s ease;
}

.url-input:focus {
  outline: none;
  border-color: #3b82f6;
  box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
}

.url-upload-btn {
  padding: 10px 24px;
  background-color: #3b82f6;
  color: white;
  border: none;
  border-radius: 6px;
  font-size: 14px;
  font-weight: 500;
  cursor: pointer;
  transition: all 0.2s ease;
  white-space: nowrap;
}

.url-upload-btn:hover:not(:disabled) {
  background-color: #2563eb;
  transform: translateY(-1px);
  box-shadow: 0 4px 6px rgba(59, 130, 246, 0.2);
}

.url-upload-btn:disabled {
  background-color: #9ca3af;
  cursor: not-allowed;
  opacity: 0.6;
}

.url-upload-btn i {
  margin-right: 6px;
}

/* 上传队列样式 */
.upload-queue {
  margin-top: 20px;
  background-color: #f8f9fa;
  border-radius: 10px;
  padding: 20px;
  border: 1px solid #e5e7eb;
}



.queue-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.queue-item {
  position: relative;
  padding: 12px 16px;
  background-color: white;
  border-radius: 8px;
  border: 1px solid #e5e7eb;
  overflow: hidden;
  transition: all 0.2s ease;
}

.queue-item:hover {
  box-shadow: 0 2px 4px rgba(0,0,0,0.05);
  border-color: #d1d5db;
}

.queue-item::before {
  content: '';
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background-color: rgba(0, 0, 0, 0.1);
  opacity: 0;
  transition: opacity 0.3s ease;
  pointer-events: none;
}

.queue-item.uploading::before {
  opacity: 1;
}

.queue-item.uploading::after {
  content: '';
  position: absolute;
  top: 0;
  left: 0;
  width: var(--progress-width, 0%);
  height: 100%;
  background: linear-gradient(90deg, rgba(59, 130, 246, 0.2) 0%, rgba(59, 130, 246, 0.1) 100%);
  transition: width 0.3s ease;
  pointer-events: none;
  z-index: 1;
}

.item-content {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  position: relative;
  z-index: 2;
}

.item-preview {
  width: 48px;
  height: 48px;
  border-radius: 6px;
  overflow: hidden;
  flex-shrink: 0;
  box-shadow: 0 1px 2px rgba(0,0,0,0.1);
}

.preview-image {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.preview-placeholder {
  width: 100%;
  height: 100%;
  background-color: #f3f4f6;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #9ca3af;
}

.item-details {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}


.item-row {
  display: flex;
  align-items: center;
  gap: 6px;
  position: relative;
  padding-right: 120px; /* 为悬浮按钮留出空间 */
}

.status-text {
  font-size: 12px;
  font-weight: 500;
  flex-shrink: 0;
}

.status-success {
  color: #059669;
}

.status-error {
  color: #dc2626;
}

.status-uploading {
  color: #2563eb;
}

.status-waiting {
  color: #6b7280;
}

.item-size {
  font-size: 12px;
  color: #6b7280;
  flex-shrink: 0;
}

.item-preview {
  width: 52px;
  height: 52px;
  border-radius: 6px;
  overflow: hidden;
  flex-shrink: 0;
  box-shadow: 0 1px 2px rgba(0,0,0,0.1);
}

.preview-image {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.preview-placeholder {
  width: 100%;
  height: 100%;
  background-color: #f3f4f6;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #9ca3af;
}

.item-info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.item-name {
  font-size: 14px;
  font-weight: 500;
  color: #374151;
  word-break: break-word;
  line-height: 1.4;
  max-height: 2.8em; /* 限制为2行 */
  overflow: hidden;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
}

.item-meta {
  display: flex;
  align-items: center;
  gap: 12px;
  font-size: 12px;
  color: #6b7280;
}

.item-status {
  flex-shrink: 0;
}

.item-size {
  flex-shrink: 0;
}



.status-text {
  font-size: 12px;
  font-weight: 500;
}

.status-success {
  color: #059669;
}

.status-error {
  color: #dc2626;
}

.error-text {
  font-size: 12px;
  color: #dc2626;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 40%;
}

.status-uploading {
  color: #2563eb;
}

.status-waiting {
  color: #6b7280;
}



.item-actions {
  display: flex;
  gap: 4px;
  position: absolute;
  right: 0;
  top: 0;
}

.action-btn {
  border-radius: 6px;
  border: none;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: all 0.2s ease;
  font-size: 11px;
  font-weight: 500;
  padding: 6px 10px;
  gap: 4px;
  white-space: nowrap;
  flex-shrink: 0;
  box-shadow: 0 1px 2px rgba(0,0,0,0.05);
}

.btn-text {
  display: inline;
}

.upload-btn {
  background-color: #10b981;
  color: white;
  min-width: 52px;
}

.upload-btn:hover {
  background-color: #059669;
  transform: translateY(-1px);
  box-shadow: 0 2px 4px rgba(16, 185, 129, 0.3);
}

.cancel-btn {
  background-color: #ef4444;
  color: white;
  min-width: 52px;
}

.cancel-btn:hover {
  background-color: #dc2626;
  transform: translateY(-1px);
  box-shadow: 0 2px 4px rgba(239, 68, 68, 0.3);
}

.remove-btn {
  background-color: #6b7280;
  color: white;
  width: 32px;
  height: 32px;
  padding: 0;
  border-radius: 6px;
  opacity: 0.8;
}

.remove-btn:hover {
  background-color: #4b5563;
  opacity: 1;
  transform: translateY(-1px);
}

.action-btn {
  border-radius: 6px;
  border: none;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: all 0.2s ease;
  font-size: 12px;
  font-weight: 500;
  padding: 6px 12px;
  gap: 4px;
  white-space: nowrap;
  flex-shrink: 0;
  box-shadow: 0 1px 2px rgba(0,0,0,0.05);
}

.btn-text {
  display: inline;
}

.upload-btn {
  background-color: #3b82f6;
  color: white;
  min-width: 56px;
}

.upload-btn:hover {
  background-color: #2563eb;
  transform: translateY(-1px);
  box-shadow: 0 4px 6px rgba(59, 130, 246, 0.2);
}

.cancel-btn {
  background-color: #f3f4f6;
  color: #6b7280;
  min-width: 56px;
  border: 1px solid #e5e7eb;
}

.cancel-btn:hover {
  background-color: #e5e7eb;
  color: #374151;
  border-color: #d1d5db;
  transform: translateY(-1px);
}

.remove-btn {
  background-color: #f3f4f6;
  color: #6b7280;
  width: 32px;
  height: 32px;
  padding: 0;
  border-radius: 6px;
  border: 1px solid #e5e7eb;
  box-shadow: 0 1px 2px rgba(0,0,0,0.05);
}

.upload-btn {
  background-color: #3b82f6;
  color: white;
  min-width: 50px;
}

.upload-btn:hover {
  background-color: #2563eb;
  transform: translateY(-1px);
  box-shadow: 0 2px 4px rgba(59, 130, 246, 0.2);
}

.cancel-btn {
  background-color: #f3f4f6;
  color: #6b7280;
  min-width: 50px;
}

.cancel-btn:hover {
  background-color: #e5e7eb;
  color: #374151;
  transform: translateY(-1px);
}

.remove-btn {
  background-color: #f3f4f6;
  color: #6b7280;
  width: 32px;
  height: 32px;
  padding: 0;
  border-radius: 4px;
}

.remove-btn:hover {
  background-color: #ef4444;
  color: white;
  transform: translateY(-1px);
  box-shadow: 0 2px 4px rgba(239, 68, 68, 0.2);
}

/* 链接生成样式 */
.link-generator {
  margin-top: 16px;
  background-color: #f8f9fa;
  border-radius: 8px;
  padding: 16px;
}



.images-links-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.image-link-item {
  padding: 12px;
  background-color: #f9fafb;
  border-radius: 6px;
  border: 1px solid #e5e7eb;
}



.tab-container {
  background-color: white;
  border-radius: 6px;
  overflow: hidden;
}

.tab-header {
  display: flex;
  border-bottom: 1px solid #e5e7eb;
}

.tab-btn {
  flex: 1;
  padding: 10px 16px;
  background: none;
  border: none;
  cursor: pointer;
  font-size: 14px;
  color: #6b7280;
  transition: all 0.2s;
  border-bottom: 2px solid transparent;
}

.tab-btn:hover {
  color: #374151;
  background-color: #f9fafb;
}

.tab-active {
  color: #8b5cf6;
  border-bottom-color: #8b5cf6;
}

.tab-content {
  padding: 12px;
}

.link-display {
  display: flex;
  gap: 8px;
}

.link-input {
  flex: 1;
  padding: 8px 12px;
  border: 1px solid #d1d5db;
  border-radius: 6px;
  font-size: 14px;
  background-color: #f9fafb;
  color: #374151;
}

.copy-btn {
  padding: 8px 12px;
  background-color: #3b82f6;
  color: white;
  border: none;
  border-radius: 6px;
  cursor: pointer;
  transition: background-color 0.2s;
}

.copy-btn:hover {
  background-color: #2563eb;
}

.upload-notice {
  margin-top: 24px;
  padding: 16px;
  background-color: #f8f9fa;
  border-radius: 8px;
  border-left: 4px solid #f59e0b;
}

/* 响应式设计 */
@media (max-width: 768px) {
  .upload-page {
    padding: 0 12px;
  }

  .upload-card {
    padding: 16px;
    border-radius: 8px;
  }

  /* 卡片头部移动端优化 */
  .card-header {
    flex-direction: column;
    gap: 16px;
    margin-bottom: 20px;
  }

  .header-left {
    text-align: center;
  }

  .header-right {
    width: 100%;
  }

  .strategy-selector {
    min-width: auto;
    width: 100%;
  }

  .strategy-select {
    width: 100%;
  }

  /* 上传区域移动端优化 */
  .upload-area {
    padding: 40px 16px;
    border-radius: 6px;
  }

  .upload-icon i {
    font-size: 3rem; /* text-4xl 替代 text-5xl */
  }

  .upload-area h3 {
    font-size: 16px;
    margin-bottom: 8px;
  }

  .upload-area p {
    font-size: 12px;
  }

  /* URL上传区域移动端优化 */
  .url-upload-section {
    margin-top: 20px;
    padding: 16px;
  }

  .url-upload-form {
    flex-direction: column;
    gap: 12px;
  }

  .url-input {
    width: 100%;
  }

  .url-upload-btn {
    width: 100%;
    justify-content: center;
  }

  /* 上传队列移动端优化 */
  .upload-queue {
    padding: 16px;
    margin-top: 16px;
    border-radius: 8px;
  }

  .link-generator {
    padding: 16px;
    margin-top: 16px;
  }

  .queue-item {
    padding: 12px;
    gap: 10px;
  }

  .item-content {
    gap: 10px;
  }

  .item-preview {
    width: 44px;
    height: 44px;
  }

  .item-details {
    gap: 6px;
  }

  .item-name {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 1;
    overflow: hidden;

  }

  .item-row {
    gap: 4px;
    position: relative;
    padding-right: 100px; /* 移动端为悬浮按钮留出空间 */
  }

  .status-text {
    font-size: 11px;
  }

  .item-size {
    font-size: 11px;
  }

  .item-actions {
    gap: 3px;
    position: absolute;
    right: 0;
    top: 0;
  }

  .item-row {
    gap: 6px;
  }

  .status-text {
    font-size: 11px;
  }

  .item-size {
    font-size: 11px;
  }



  .action-btn {
    padding: 6px 8px;
    font-size: 11px;
    min-width: 44px;
  }

  .btn-text {
    display: inline;
  }

  .remove-btn {
    width: 32px;
    height: 32px;
  }

  .item-content {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    width: 100%;
  }

  .item-preview {
    width: 40px;
    height: 40px;
    flex-shrink: 0;
  }

  .item-info {
    flex: 1;
    min-width: 0;
    max-width: calc(100% - 48px); /* 预览图宽度40px + gap 8px */
    display: flex;
    flex-direction: column;
    gap: 3px;
  }



  .item-meta {
    display: flex;
    flex-direction: column;
    gap: 2px;
    font-size: 11px;
    color: #6b7280;
  }

  .item-status,
  .item-size {
    font-size: 10px;
  }

  .status-text {
    font-size: 10px;
    font-weight: 600;
    flex-shrink: 0;
  }

  /* 优化移动端状态显示 */
  .item-size {
    flex-direction: row;
    align-items: center;
    gap: 4px;
    flex-wrap: wrap;
  }

  .item-actions {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }

  .action-btn {
    padding: 5px 10px;
    font-size: 11px;
    border-radius: 5px;
    white-space: nowrap;
    min-width: auto;
    box-shadow: 0 1px 2px rgba(0,0,0,0.05);
  }

  .upload-btn,
  .cancel-btn {
    flex: 1;
    max-width: 52px;
    border: 1px solid transparent;
  }

  .upload-btn {
    border-color: #3b82f6;
  }

  .cancel-btn {
    border-color: #e5e7eb;
  }

  .upload-btn,
  .cancel-btn {
    flex: 1;
    max-width: 48px;
  }

  .remove-btn {
    width: 32px;
    padding: 6px;
  }

  .action-btn i {
    margin-right: 3px;
  }

  /* 在移动端保留按钮文本 */
  .btn-text {
    display: inline;
  }

  .upload-btn {
    flex: 1;
    max-width: 70px;
    background-color: #10b981;
    color: white;
  }

  .upload-btn:hover {
    background-color: #059669;
  }

  .cancel-btn {
    flex: 1;
    max-width: 70px;
    background-color: #f87171;
    color: white;
  }

  .cancel-btn:hover {
    background-color: #dc2626;
  }

  .remove-btn {
    width: 32px;
    padding: 6px;
    background-color: #9ca3af;
    color: white;
  }

  .remove-btn:hover {
    background-color: #6b7280;
  }

  /* 标签页移动端优化 */
  .tab-header {
    flex-wrap: wrap;
    gap: 4px;
  }

  .tab-btn {
    flex: 1;
    min-width: 70px;
    padding: 8px 6px;
    font-size: 12px;
  }

  /* 链接显示移动端优化 */
  .link-display {
    flex-direction: column;
    gap: 8px;
  }

  .link-input {
    font-size: 12px;
  }

  .copy-btn {
    width: 100%;
    justify-content: center;
  }

  /* 上传须知移动端优化 */
  .upload-notice {
    margin-top: 16px;
    padding: 12px;
  }

  .upload-notice ul {
    gap: 8px;
  }

  .upload-notice li {
    font-size: 12px;
  }

  /* 移动端额外优化 */
  .header-left h2 {
    font-size: 18px;
    margin-bottom: 4px;
  }

  .header-left p {
    font-size: 13px;
  }

  .strategy-label {
    font-size: 13px;
  }

  .url-upload-header h3 {
    font-size: 14px;
  }

  .url-upload-btn {
    font-size: 13px;
    padding: 8px 16px;
  }

  /* 确保在移动端不出现水平滚动 */
  .upload-page,
  .upload-card {
    overflow-x: hidden;
  }
}

/* 动画效果 */
@keyframes fadeIn {
  from {
    opacity: 0;
    transform: translateY(20px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

.upload-card {
  animation: fadeIn 0.5s ease-out;
}
.queue-toolbar { display:flex; align-items:center; gap:14px; margin-bottom:12px; flex-wrap:wrap; }
.queue-count { font-size:13px; color:#6b7280; }
.watermark-toggle { font-size:13px; color:#92400e; display:inline-flex; align-items:center; gap:6px; cursor:pointer; }
.upload-all-btn { margin-left:auto; padding:8px 18px; background:#3b82f6; color:#fff; border:none; border-radius:8px; cursor:pointer; font-size:14px; }
.upload-all-btn:disabled { opacity:.55; cursor:not-allowed; }

.more-toggle { display: none; }
.recent-strip { display: none; }
@media (max-width: 768px) {
  .upload-card { box-shadow: none; background: transparent; padding: 0; }
  .card-header { margin-bottom: 12px; }
  .header-left h2 { font-size: 22px; text-align: left; }
  .header-left p { display: none; }
  .upload-area { padding: 56px 16px; border-radius: 16px; background: #fff; }
  .more-toggle {
    display: flex; width: 100%; align-items: center; justify-content: center; gap: 6px;
    margin-top: 14px; min-height: 48px; border: none; border-radius: 12px;
    background: #fff; color: #4b5563; font-size: 15px; cursor: pointer;
  }
  .recent-strip { display: block; margin-top: 18px; }
  .recent-title { font-size: 15px; font-weight: 600; color: #374151; margin-bottom: 8px; }
  .recent-row { display: flex; gap: 6px; overflow-x: auto; -webkit-overflow-scrolling: touch; }
  .recent-row img { width: 76px; height: 76px; object-fit: cover; border-radius: 8px; flex: 0 0 auto; }
  .link-generator .tab-header { display: none; }
  .queue-item .item-size { display: none; }
}

.mobile-page-title, .upload-hint-mobile { display: none; }
@media (max-width: 768px) {
  .mobile-page-title { display: block; font-size: 22px; font-weight: 700; color: #111827; margin-bottom: 10px; text-align: left; }
  .desktop-title, .upload-hint-desktop { display: none !important; }
  .upload-hint-mobile { display: block; }
  .header-left { text-align: left; }
}

@media (max-width: 768px) {
  .upload-page, .upload-card, .recent-strip { max-width: 100%; min-width: 0; }
  .upload-page { padding: 0; }
  .recent-row { max-width: 100%; }
}
</style>
