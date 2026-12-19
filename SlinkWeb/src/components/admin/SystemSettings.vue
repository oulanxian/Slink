<template>
  <div class="system-settings">
    <!-- 页面标题 -->
    <div class="page-header">
      <h1 class="text-2xl font-bold text-neutral-800 mb-2">
        <i class="fa fa-cog mr-3 text-primary"></i>
        系统设置
      </h1>
      <p class="text-neutral-600 text-sm">
        管理系统基本配置和功能开关
      </p>
    </div>

    <!-- 设置卡片 -->
    <div v-if="loading" class="loading-state">
      <i class="fa fa-spinner fa-spin"></i>
      <span>加载中...</span>
    </div>
    <div v-else class="settings-card">
      <div class="settings-section">
        <h2 class="section-title">
          <i class="fa fa-shield mr-2 text-primary"></i>
          基本设置
        </h2>
        
        <!-- 设置项列表 -->
        <div class="settings-list">
          <!-- 开放注册 -->
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">是否开放注册</div>
              <div class="setting-description">
                开启后用户可在首页自行注册账号，新用户自动分配到默认上传策略组。
              </div>
            </div>
            <div class="setting-control">
              <label class="toggle-switch">
                <input
                  type="checkbox"
                  v-model="settings.enableRegister"
                  @change="handleSettingChange('enableRegister', $event)"
                >
                <span class="toggle-slider"></span>
              </label>
            </div>
          </div>

        </div>
      </div>

      <!-- 防盗链设置 -->
      <div class="settings-section">
        <h2 class="section-title">
          <i class="fa fa-shield mr-2 text-primary"></i>
          防盗链
        </h2>
        <div class="settings-list">
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">启用防盗链</div>
              <div class="setting-description">开启后，仅允许下方域名列表中的站点引用本站图片（按 Referer 判断）。</div>
            </div>
            <div class="setting-control">
              <label class="toggle-switch">
                <input type="checkbox" v-model="settings.enableAntihotlink">
                <span class="toggle-slider"></span>
              </label>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">允许引用的域名</div>
              <div class="setting-description">逗号分隔，如 example.com,www.example.com；启用防盗链时不能为空。</div>
            </div>
            <div class="setting-control">
              <input type="text" v-model="settings.antihotlinkDomains" class="text-input" placeholder="example.com,www.example.com">
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">允许空 Referer</div>
              <div class="setting-description">直接在浏览器打开图片链接时 Referer 为空；关闭后直链打开也会被拦截。</div>
            </div>
            <div class="setting-control">
              <label class="toggle-switch">
                <input type="checkbox" v-model="settings.antihotlinkAllowEmpty">
                <span class="toggle-slider"></span>
              </label>
            </div>
          </div>
        </div>
      </div>

      <!-- 应用信息设置 -->
      <div class="settings-section">
        <h2 class="section-title">
          <i class="fa fa-info-circle mr-2 text-primary"></i>
          应用信息
        </h2>

        <div class="settings-list">
          <!-- 应用名称 -->
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">应用程序名字</div>
              <div class="setting-description">
                显示在界面和标题中的应用名称
              </div>
            </div>
            <div class="setting-control">
              <input
                type="text"
                v-model="settings.appName"
                @input="handleSettingChange('appName', $event)"
                class="text-input"
                placeholder="输入应用名称"
              >
            </div>
          </div>

          <!-- ICP许可证号 -->
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">ICP许可证号</div>
              <div class="setting-description">
                网站的ICP备案号
              </div>
            </div>
            <div class="setting-control">
              <input
                type="text"
                v-model="settings.icpNo"
                @input="handleSettingChange('icpNo', $event)"
                class="text-input"
                placeholder="输入ICP号"
              >
            </div>
          </div>
        </div>
      </div>

      <!-- 站点信息设置 -->
      <div class="settings-section">
        <h2 class="section-title">
          <i class="fa fa-globe mr-2 text-primary"></i>
          站点信息
        </h2>

        <div class="settings-list">
          <!-- 站点描述 -->
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">站点信息</div>
              <div class="setting-description">
                网站的描述信息，用于SEO优化
              </div>
            </div>
            <div class="setting-control">
              <textarea
                v-model="settings.siteDescription"
                @input="handleSettingChange('siteDescription', $event)"
                class="textarea-input"
                placeholder="输入站点描述"
                rows="2"
              ></textarea>
            </div>
          </div>

          <!-- 站点通知 -->
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">站点通知</div>
              <div class="setting-description">
                显示在网站首页的公告信息
              </div>
            </div>
            <div class="setting-control">
              <textarea
                v-model="settings.siteNotice"
                @input="handleSettingChange('siteNotice', $event)"
                class="textarea-input"
                placeholder="输入站点通知"
                rows="2"
              ></textarea>
            </div>
          </div>
        </div>
      </div>

      <!-- 用户设置 -->
      <div class="settings-section">
        <h2 class="section-title">
          <i class="fa fa-users mr-2 text-primary"></i>
          用户设置
        </h2>

        <div class="settings-list">
          <!-- 默认存储空间 -->
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">默认存储空间(bytes)</div>
              <div class="setting-description">
                新注册用户默认分配的存储空间大小（字节）
              </div>
            </div>
            <div class="setting-control">
              <input
                type="number"
                v-model="settings.userInitialCapacity"
                @input="handleSettingChange('userInitialCapacity', $event)"
                class="text-input"
                placeholder="5368709120"
                min="0"
              >
            </div>
          </div>
        </div>
      </div>

      <!-- 数据备份与恢复 -->
      <div class="settings-section">
        <h2 class="section-title">
          <i class="fa fa-database mr-2 text-primary"></i>
          数据备份与恢复
        </h2>
        <p class="text-neutral-600 text-sm mb-4">
          将 <code class="text-xs bg-neutral-100 px-1 rounded">config</code> 目录、SQLite 数据文件
          与 <code class="text-xs bg-neutral-100 px-1 rounded">static</code> 本地图片打成 zip 下载；恢复时会覆盖本机对应内容。
        </p>
        <div class="settings-list">
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">导出全量备份</div>
              <div class="setting-description">
                非 SQLite 部署时仅包含配置文件与 static，数据库需自行用外部工具迁移。
              </div>
            </div>
            <div class="setting-control">
              <button
                type="button"
                class="save-button"
                :disabled="backupExporting"
                @click="downloadFullBackup"
              >
                <i v-if="backupExporting" class="fa fa-spinner fa-spin mr-2" />
                <i v-else class="fa fa-download mr-2" />
                {{ backupExporting ? '打包中…' : '下载 zip' }}
              </button>
            </div>
          </div>
          <div class="setting-item">
            <div class="setting-info">
              <div class="setting-title">从 zip 恢复</div>
              <div class="setting-description">
                将覆盖 config、当前 SQLite 库文件和 static 目录。请先确认本机与备份包中
                <code class="text-xs">config/database.json</code> 里数据库路径在目标机可用。
              </div>
            </div>
            <div class="setting-control flex flex-col items-end gap-2">
              <input
                ref="importInputRef"
                type="file"
                accept=".zip,application/zip"
                class="text-sm"
                @change="onImportFileChange"
              />
              <button
                type="button"
                class="reset-button"
                :disabled="backupImporting || !importFile"
                @click="runFullImport"
              >
                <i v-if="backupImporting" class="fa fa-spinner fa-spin mr-2" />
                确认恢复（覆盖本机数据）
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- 保存按钮 -->
      <div class="settings-actions">
        <button
          @click="saveSettings"
          class="save-button"
          :disabled="!hasChanges || saving"
        >
          <i v-if="saving" class="fa fa-spinner fa-spin mr-2"></i>
          <i v-else class="fa fa-save mr-2"></i>
          {{ saving ? '保存中...' : '保存更改' }}
        </button>
        <button
          @click="resetSettings"
          class="reset-button"
          :disabled="!hasChanges || saving"
        >
          <i class="fa fa-undo mr-2"></i>
          重置
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, computed, onMounted } from 'vue'
import { adminAPI } from '@/api'
import { useMessage } from '@/composables/useMessage.ts'
import { isAxiosError } from 'axios'

// 设置数据
const originalSettings = reactive({
  // 功能开关设置
  enableRegister: false,
  // 应用信息设置
  appName: '个人图床',
  icpNo: '',
  // 站点信息设置
  siteDescription: '',
  siteNotice: '',
  // 用户设置
  userInitialCapacity: '5368709120',
  enableAntihotlink: false,
  antihotlinkDomains: '',
  antihotlinkAllowEmpty: true
})

const settings = reactive({
  // 功能开关设置
  enableRegister: false,
  // 应用信息设置
  appName: '个人图床',
  icpNo: '',
  // 站点信息设置
  siteDescription: '',
  siteNotice: '',
  // 用户设置
  userInitialCapacity: '5368709120',
  enableAntihotlink: false,
  antihotlinkDomains: '',
  antihotlinkAllowEmpty: true
})

const loading = ref(false)
const saving = ref(false)
const backupExporting = ref(false)
const backupImporting = ref(false)
const importFile = ref<File | null>(null)
const importInputRef = ref<HTMLInputElement | null>(null)

const { toast } = useMessage()

// 计算是否有更改
const hasChanges = computed(() => {
  return JSON.stringify(settings) !== JSON.stringify(originalSettings)
})

// 设置变更处理（v-model 已同步，hasChanges 由深比较驱动）
const handleSettingChange = (_key: string, _event: Event) => {}

// 保存设置
const saveSettings = async () => {
  if (saving.value) return

  saving.value = true
  try {
    // 构建请求数据，映射前端字段到后端字段
    if (settings.enableAntihotlink && !settings.antihotlinkDomains.trim()) {
      toast.warning('启用防盗链时请填写允许引用的域名')
      saving.value = false
      return
    }
    const requestData = {
      enable_register: settings.enableRegister,
      enable_antihotlink: settings.enableAntihotlink,
      antihotlink_domains: settings.antihotlinkDomains.trim(),
      antihotlink_allow_empty: settings.antihotlinkAllowEmpty,
      app_name: settings.appName,
      icp_no: settings.icpNo,
      site_description: settings.siteDescription,
      site_notice: settings.siteNotice,
      user_initial_capacity: settings.userInitialCapacity
    }


    const response = await adminAPI.updateSystemConfigs(requestData)

    if (response.data && response.data.status) {
      // 更新原始设置
      Object.assign(originalSettings, JSON.parse(JSON.stringify(settings)))
      toast.success('设置已保存成功！')
    } else {
      toast.error(`保存失败: ${response.data?.message || '未知错误'}`)
    }
  } catch (error: any) {
    const errorMsg = error.response?.data?.error || error.message || '未知错误'
    toast.error(`保存失败: ${errorMsg}`)
  } finally {
    saving.value = false
  }
}

// 重置设置
const resetSettings = () => {
  // 重置为原始设置
  Object.assign(settings, JSON.parse(JSON.stringify(originalSettings)))
}

const onImportFileChange = (e: Event) => {
  const t = e.target as HTMLInputElement
  importFile.value = t.files && t.files[0] ? t.files[0] : null
}

const downloadFullBackup = async () => {
  if (backupExporting.value) return
  backupExporting.value = true
  try {
    const res = await adminAPI.exportFullBackup()
    const blob = res.data
    if (!(blob instanceof Blob) || blob.size < 10) {
      toast.error('下载失败：响应不是有效的压缩包')
      return
    }
    const raw = new Date().toISOString().slice(0, 19)
    const name = `slink-backup-${raw.replace(/-/g, '').replace(/:/g, '').replace('T', '')}.zip`
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.click()
    URL.revokeObjectURL(url)
    toast.success('备份已开始下载')
  } catch (e: unknown) {
    if (isAxiosError(e) && e.response?.data instanceof Blob) {
      try {
        const t = await (e.response.data as Blob).text()
        const j = JSON.parse(t) as { message?: string }
        toast.error(j.message || '导出失败')
      } catch {
        toast.error('导出失败')
      }
    } else {
      toast.error('导出失败')
    }
  } finally {
    backupExporting.value = false
  }
}

const runFullImport = async () => {
  if (!importFile.value || backupImporting.value) return
  if (!window.confirm('将覆盖本机 config、数据库与 static，是否继续？')) {
    return
  }
  backupImporting.value = true
  try {
    const res = await adminAPI.importFullBackup(importFile.value)
    const d = res.data
    if (d?.status === true) {
      toast.success(d.message || '恢复成功')
      importFile.value = null
      if (importInputRef.value) importInputRef.value.value = ''
    } else {
      toast.error(d?.message || '恢复失败')
    }
  } catch (e: unknown) {
    const msg = isAxiosError(e) ? (e.response?.data as { message?: string })?.message : undefined
    toast.error(msg || (e as Error).message || '恢复失败')
  } finally {
    backupImporting.value = false
  }
}

// 加载设置
const loadSettings = async () => {
  loading.value = true
  try {
    const response = await adminAPI.getSystemConfigs()

    if (response.data && response.data.status) {
      const data = response.data.data

      // 更新设置，映射后端字段到前端字段
      settings.enableRegister = data.enable_register === true || data.enable_register === 'true'
      settings.enableAntihotlink = data.enable_antihotlink === true || data.enable_antihotlink === 'true'
      settings.antihotlinkDomains = data.antihotlink_domains || ''
      settings.antihotlinkAllowEmpty = !(data.antihotlink_allow_empty === false || data.antihotlink_allow_empty === 'false')
      settings.appName = data.app_name || '个人图床'
      settings.icpNo = data.icp_no || ''
      settings.siteDescription = data.site_description || ''
      settings.siteNotice = data.site_notice || ''
      settings.userInitialCapacity = data.user_initial_capacity || '5368709120'


      // 保存原始设置
      Object.assign(originalSettings, JSON.parse(JSON.stringify(settings)))
    } else {
    }
  } catch (error: any) {
    const errorMsg = error.response?.data?.error || error.message || '未知错误'
  } finally {
    loading.value = false
  }
}

// 生命周期
onMounted(async () => {
  await loadSettings()
})
</script>

<style scoped>
.system-settings {
  padding: 24px;
  max-width: 800px;
  margin: 0 auto;
}

.page-header {
  margin-bottom: 32px;
}

.settings-card {
  background-color: #fff;
  border-radius: 12px;
  padding: 24px;
  box-shadow: 0 1px 3px rgba(0,0,0,0.05);
}

.settings-section {
  margin-bottom: 32px;
}

.section-title {
  font-size: 18px;
  font-weight: 600;
  color: #374151;
  margin-bottom: 24px;
  display: flex;
  align-items: center;
}

.settings-list {
  margin: 0;
  padding: 0;
}

.setting-item {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  padding: 20px 0;
  border-bottom: 1px solid #f3f4f6;
}

.setting-item:last-child {
  border-bottom: none;
}

.setting-info {
  flex: 1;
  margin-right: 24px;
}

.setting-title {
  font-size: 16px;
  font-weight: 500;
  color: #374151;
  margin-bottom: 4px;
}

.setting-description {
  font-size: 14px;
  color: #6b7280;
  line-height: 1.5;
}

.setting-control {
  flex-shrink: 0;
}

/* 开关样式 */
.toggle-switch {
  position: relative;
  display: inline-block;
  width: 50px;
  height: 24px;
}

.toggle-switch input {
  opacity: 0;
  width: 0;
  height: 0;
}

.toggle-slider {
  position: absolute;
  cursor: pointer;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background-color: #d1d5db;
  transition: 0.3s;
  border-radius: 24px;
}

.toggle-slider:before {
  position: absolute;
  content: "";
  height: 18px;
  width: 18px;
  left: 3px;
  bottom: 3px;
  background-color: white;
  transition: 0.3s;
  border-radius: 50%;
}

input:checked + .toggle-slider {
  background-color: #3b82f6;
}

input:checked + .toggle-slider:before {
  transform: translateX(26px);
}

/* 输入框样式 */
.text-input, .textarea-input, .select-input {
  padding: 8px 12px;
  border: 1px solid #d1d5db;
  border-radius: 6px;
  font-size: 14px;
  transition: border-color 0.2s ease, box-shadow 0.2s ease;
  width: 100%;
  max-width: 300px;
}

.text-input:focus, .textarea-input:focus, .select-input:focus {
  outline: none;
  border-color: #3b82f6;
  box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
}

.textarea-input {
  resize: vertical;
  min-height: 60px;
}

.select-input {
  background-color: #fff;
  cursor: pointer;
}

/* 按钮样式 */
.settings-actions {
  display: flex;
  gap: 12px;
  justify-content: flex-end;
  padding-top: 24px;
  border-top: 1px solid #f3f4f6;
}

.save-button, .reset-button {
  padding: 10px 20px;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 500;
  transition: all 0.2s ease;
  display: flex;
  align-items: center;
}

.save-button {
  background-color: #3b82f6;
  color: white;
  border: none;
}

.save-button:hover:not(:disabled) {
  background-color: #2563eb;
  transform: translateY(-1px);
}

.save-button:disabled {
  background-color: #9ca3af;
  cursor: not-allowed;
  transform: none;
}

.reset-button {
  background-color: #f3f4f6;
  color: #6b7280;
  border: 1px solid #d1d5db;
}

.reset-button:hover:not(:disabled) {
  background-color: #e5e7eb;
  transform: translateY(-1px);
}

.reset-button:disabled {
  background-color: #f9fafb;
  color: #d1d5db;
  cursor: not-allowed;
  transform: none;
}

/* 响应式设计 */
@media (max-width: 768px) {
  .system-settings {
    padding: 16px;
  }
  
  .settings-card {
    padding: 16px;
  }
  
  .setting-item {
    flex-direction: column;
    align-items: flex-start;
  }
  
  .setting-info {
    margin-right: 0;
    margin-bottom: 12px;
  }
  
  .settings-actions {
    flex-direction: column;
  }
  
  .save-button, .reset-button {
    width: 100%;
    justify-content: center;
  }
}

/* 动画效果 */
.setting-item {
  transition: background-color 0.2s ease;
}

.setting-item:hover {
  background-color: #f9fafb;
  border-radius: 8px;
  padding: 20px 12px;
  margin: 0 -12px;
}

/* 加载动画 */
@keyframes fadeInUp {
  from {
    opacity: 0;
    transform: translateY(20px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

.settings-card {
  animation: fadeInUp 0.5s ease-out;
}
</style> 
