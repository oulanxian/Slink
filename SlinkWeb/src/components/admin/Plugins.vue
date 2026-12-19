<template>
  <PageLayout
    title="插件"
    description="AI 等能力做成插件按需安装，不用就不占空间，核心保持小体积"
    icon-class="fa fa-puzzle-piece"
  >
    <div v-if="loading" class="loading-indicator">
      <i class="fa fa-spinner fa-spin"></i> 加载中...
    </div>

    <div v-else-if="errorText" class="error-banner">
      <i class="fa fa-exclamation-circle mr-1"></i>{{ errorText }}
      <button type="button" class="retry-btn" @click="loadPlugins">重试</button>
    </div>

    <div v-else-if="plugins.length === 0" class="empty-state">
      <i class="fa fa-puzzle-piece empty-icon"></i>
      <p>暂无可用插件</p>
    </div>

    <div v-else class="plugin-grid">
      <div v-for="plugin in plugins" :key="plugin.id" class="plugin-card">
        <div class="plugin-head">
          <div class="plugin-icon"><i class="fa fa-puzzle-piece"></i></div>
          <div class="plugin-title-wrap">
            <div class="plugin-name">
              {{ plugin.name }}
              <span v-if="plugin.version" class="plugin-version">v{{ plugin.version }}</span>
            </div>
            <div class="plugin-status" :class="statusClass(plugin)">
              <i class="fa fa-circle status-dot"></i>{{ statusText(plugin) }}
            </div>
          </div>
        </div>

        <p v-if="plugin.description" class="plugin-desc">{{ plugin.description }}</p>

        <div v-if="plugin.capabilities?.length" class="capability-tags">
          <span v-for="cap in plugin.capabilities" :key="cap" class="capability-tag">{{ capabilityLabel(cap) }}</span>
        </div>

        <div class="plugin-meta">
          <span v-if="plugin.size_mb != null"><i class="fa fa-hdd-o mr-1"></i>{{ formatSize(plugin.size_mb) }}</span>
          <span v-if="plugin.memory_mb != null"><i class="fa fa-microchip mr-1"></i>约 {{ formatSize(plugin.memory_mb) }} 内存</span>
        </div>

        <div class="plugin-actions">
          <template v-if="!plugin.available">
            <button type="button" class="btn btn-disabled" disabled>即将推出</button>
          </template>
          <template v-else-if="!plugin.installed">
            <button
              type="button"
              class="btn btn-primary"
              :disabled="busyId === plugin.id"
              @click="doAction(plugin, 'install')"
            >
              <i v-if="busyId === plugin.id" class="fa fa-spinner fa-spin mr-1"></i>
              <i v-else class="fa fa-download mr-1"></i>安装
            </button>
          </template>
          <template v-else>
            <button
              v-if="!plugin.running"
              type="button"
              class="btn btn-primary"
              :disabled="busyId === plugin.id"
              @click="doAction(plugin, 'start')"
            >
              <i v-if="busyId === plugin.id" class="fa fa-spinner fa-spin mr-1"></i>
              <i v-else class="fa fa-play mr-1"></i>启动
            </button>
            <button
              v-else
              type="button"
              class="btn btn-default"
              :disabled="busyId === plugin.id"
              @click="doAction(plugin, 'stop')"
            >
              <i v-if="busyId === plugin.id" class="fa fa-spinner fa-spin mr-1"></i>
              <i v-else class="fa fa-stop mr-1"></i>停止
            </button>
            <button
              type="button"
              class="btn btn-danger-outline"
              :disabled="busyId === plugin.id"
              @click="doAction(plugin, 'uninstall')"
            >
              <i class="fa fa-trash mr-1"></i>卸载
            </button>
          </template>
        </div>
      </div>
    </div>
  </PageLayout>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { pluginAPI, type PluginItem } from '../../api'
import PageLayout from './PageLayout.vue'
import { useMessage } from '../../composables/useMessage'
import { errorMessage } from '../../utils/request'

const { toast, confirm } = useMessage()

const plugins = ref<PluginItem[]>([])
const loading = ref(false)
const errorText = ref('')
const busyId = ref<string | null>(null)

const capabilityLabels: Record<string, string> = {
  embed: '建立向量索引',
  embed_batch: '批量建索引',
  search: '语义搜索',
  similar: '以图搜图',
  delete: '数据清理',
  embedding: '向量语义搜索',
  'semantic-search': '语义搜索',
  face: '人脸聚类',
  'face-recognition': '人脸聚类',
  detect: '人脸检测',
  detect_batch: '批量人脸检测',
  persons: '人物列表',
  person_images: '人物照片',
  rename: '人物改名',
  merge: '人物合并',
  tag: '自动标签',
  tagging: '自动标签',
  tag_batch: '批量打标签',
  nsfw: '敏感内容检测',
  ocr: '文字识别',
  ocr_batch: '批量文字识别',
  search_text: '文字搜索',
  dewatermark: '去水印',
  inpaint: '去水印修复',
  detect_watermark: '水印检测',
  upscale: '超分辨率',
}
const capabilityLabel = (cap: string) => capabilityLabels[cap] || cap

const formatSize = (mb: number) =>
  mb >= 1024 ? `${(mb / 1024).toFixed(1)} GB` : `${Math.round(mb)} MB`

const statusText = (plugin: PluginItem) => {
  if (!plugin.available) return '即将推出'
  if (!plugin.installed) return '未安装'
  if (plugin.running) return plugin.healthy === false ? '运行中（异常）' : '运行中'
  return '已安装，未启动'
}
const statusClass = (plugin: PluginItem) => {
  if (!plugin.available) return 'status-soon'
  if (!plugin.installed) return 'status-idle'
  if (plugin.running) return plugin.healthy === false ? 'status-warn' : 'status-running'
  return 'status-installed'
}

async function loadPlugins() {
  loading.value = true
  errorText.value = ''
  try {
    const res = await pluginAPI.list()
    if (res.data?.status) {
      const list = res.data.data?.plugins
      plugins.value = Array.isArray(list) ? list : []
    } else {
      errorText.value = `插件列表加载失败：${res.data?.message || '接口暂不可用'}`
      plugins.value = []
    }
  } catch (e: any) {
    errorText.value = `插件列表加载失败：${errorMessage(e, '接口暂不可用')}`
    plugins.value = []
  } finally {
    loading.value = false
  }
}

type PluginAction = 'install' | 'start' | 'stop' | 'uninstall'
const actionLabels: Record<PluginAction, string> = {
  install: '安装',
  start: '启动',
  stop: '停止',
  uninstall: '卸载',
}

async function doAction(plugin: PluginItem, action: PluginAction) {
  if (busyId.value) return
  if (action === 'uninstall') {
    const confirmed = await confirm.danger(
      `确定要卸载插件「${plugin.name}」吗？插件文件和模型将被删除，已生成的数据不受影响。`,
      '卸载插件'
    )
    if (!confirmed) return
  }
  busyId.value = plugin.id
  try {
    const res = await pluginAPI[action](plugin.id)
    if (res.data?.status) {
      toast.success(`插件「${plugin.name}」${actionLabels[action]}成功`)
    } else {
      toast.error(res.data?.message || `${actionLabels[action]}失败`)
    }
  } catch (e: any) {
    toast.error(errorMessage(e, `${actionLabels[action]}失败`))
  } finally {
    busyId.value = null
    // 操作后刷新真实状态（安装/启动可能异步，状态以后端为准）
    await loadPlugins()
  }
}

onMounted(loadPlugins)
</script>

<style scoped>
.loading-indicator {
  display: flex;
  align-items: center;
  gap: 8px;
  color: #6b7280;
  font-size: 14px;
  padding: 24px 0;
}
.error-banner {
  background: #fef2f2;
  border: 1px solid #fecaca;
  color: #b91c1c;
  border-radius: 8px;
  padding: 12px 16px;
  font-size: 14px;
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
.plugin-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: 20px;
}
.plugin-card {
  background: #fff;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05);
  padding: 20px;
  display: flex;
  flex-direction: column;
}
.plugin-head {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
}
.plugin-icon {
  width: 44px;
  height: 44px;
  border-radius: 8px;
  background: #eff6ff;
  color: #3b82f6;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 20px;
  flex-shrink: 0;
}
.plugin-name {
  font-size: 16px;
  font-weight: 600;
  color: #1f2937;
}
.plugin-version {
  font-size: 12px;
  font-weight: 400;
  color: #9ca3af;
  margin-left: 6px;
}
.plugin-status {
  font-size: 12px;
  margin-top: 3px;
  display: flex;
  align-items: center;
  gap: 5px;
}
.status-dot {
  font-size: 8px;
}
.status-running { color: #16a34a; }
.status-warn { color: #d97706; }
.status-installed { color: #3b82f6; }
.status-idle { color: #9ca3af; }
.status-soon { color: #9ca3af; }
.plugin-desc {
  font-size: 14px;
  color: #6b7280;
  line-height: 1.6;
  margin: 0 0 12px;
  flex: 1;
}
.capability-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 12px;
}
.capability-tag {
  font-size: 12px;
  color: #2563eb;
  background: #eff6ff;
  border-radius: 999px;
  padding: 2px 10px;
}
.plugin-meta {
  display: flex;
  gap: 16px;
  font-size: 13px;
  color: #6b7280;
  margin-bottom: 16px;
  flex-wrap: wrap;
}
.plugin-actions {
  display: flex;
  gap: 10px;
}
.btn {
  padding: 8px 18px;
  border-radius: 8px;
  font-size: 14px;
  cursor: pointer;
  border: 1px solid transparent;
  display: inline-flex;
  align-items: center;
}
.btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}
.btn-primary {
  background: #3b82f6;
  color: #fff;
}
.btn-primary:hover:not(:disabled) {
  background: #2563eb;
}
.btn-default {
  background: #fff;
  border-color: #d1d5db;
  color: #374151;
}
.btn-default:hover:not(:disabled) {
  border-color: #3b82f6;
  color: #3b82f6;
}
.btn-danger-outline {
  background: #fff;
  border-color: #fecaca;
  color: #dc2626;
}
.btn-danger-outline:hover:not(:disabled) {
  background: #fef2f2;
}
.btn-disabled {
  background: #f3f4f6;
  color: #9ca3af;
  cursor: not-allowed;
}
@media (max-width: 768px) {
  .plugin-grid {
    grid-template-columns: 1fr;
    gap: 14px;
  }
  .plugin-card {
    padding: 16px;
  }
  .plugin-actions {
    flex-wrap: wrap;
  }
  .plugin-actions .btn {
    flex: 1;
    justify-content: center;
    min-height: 44px;
  }
}
</style>
