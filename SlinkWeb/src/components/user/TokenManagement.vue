<template>
  <PageLayout title="访问令牌" description="个人访问令牌（PAT），供脚本 / App 调用图片接口，创建后完整令牌只显示一次" icon-class="fa fa-key">
    <div class="card">
      <div class="create-row">
        <input v-model="newName" type="text" class="text-input" placeholder="令牌名称，例如：PicGo / 脚本" maxlength="64" @keyup.enter="create" />
        <button type="button" class="btn-primary" :disabled="busy || !newName.trim()" @click="create">
          <i class="fa" :class="busy ? 'fa-spinner fa-spin' : 'fa-plus'"></i> 创建令牌
        </button>
      </div>

      <div v-if="justCreated" class="created-box">
        <p class="created-tip"><i class="fa fa-exclamation-triangle mr-1"></i>新令牌只显示这一次，请立即保存：</p>
        <div class="link-row">
          <input :value="justCreated" readonly class="text-input mono" @focus="($event.target as HTMLInputElement).select()" />
          <button type="button" class="btn-primary" @click="copy(justCreated)">复制</button>
        </div>
      </div>

      <div v-if="loading" class="empty"><i class="fa fa-spinner fa-spin mr-2"></i>加载中…</div>
      <div v-else-if="tokens.length === 0" class="empty">暂无令牌</div>
      <table v-else class="token-table">
        <thead><tr><th>名称</th><th>令牌前缀</th><th>过期时间</th><th>创建时间</th><th></th></tr></thead>
        <tbody>
          <tr v-for="t in tokens" :key="t.id">
            <td>{{ t.api_name }}</td>
            <td class="mono" title="仅为前缀，不能用于调用">{{ t.token }}</td>
            <td>{{ t.expires_at ? formatDate(t.expires_at) : '永不过期' }}</td>
            <td>{{ formatDate(t.created_at) }}</td>
            <td class="actions">
              <button type="button" class="btn-danger" @click="remove(t)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
      <p class="hint">调用方式：请求头 <code>Authorization: Bearer &lt;令牌&gt;</code>，接口说明见「开放 API」。</p>
    </div>
  </PageLayout>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import PageLayout from '../admin/PageLayout.vue'
import { tokenAPI, type PersonalToken } from '../../api'
import { copyText } from '../../utils/copy'
import { useMessage } from '../../composables/useMessage'

const { toast, confirm } = useMessage()
const tokens = ref<PersonalToken[]>([])
const newName = ref('')
const justCreated = ref('')
const loading = ref(false)
const busy = ref(false)

async function load() {
  loading.value = true
  try {
    const res = await tokenAPI.list()
    tokens.value = res.data?.status && Array.isArray(res.data.data) ? res.data.data : []
  } catch (e: any) {
    toast.error(e?.response?.data?.message || '加载令牌失败')
  } finally {
    loading.value = false
  }
}

async function create() {
  if (busy.value || !newName.value.trim()) return
  busy.value = true
  try {
    const res = await tokenAPI.create(newName.value.trim())
    if (res.data?.status) {
      justCreated.value = res.data.data?.token || ''
      newName.value = ''
      toast.success('令牌已创建')
      await load()
    } else {
      toast.error(res.data?.message || '创建失败')
    }
  } catch (e: any) {
    toast.error(e?.response?.data?.message || '创建失败')
  } finally {
    busy.value = false
  }
}

async function remove(t: PersonalToken) {
  const ok = await confirm.danger(`确定删除令牌「${t.api_name}」吗？使用它的脚本将立即失效。`, '删除令牌')
  if (!ok) return
  try {
    const res = await tokenAPI.remove(t.id)
    if (res.data?.status) {
      toast.success('已删除')
      if (justCreated.value && t.token && justCreated.value.startsWith(t.token.replace('...', ''))) justCreated.value = ''
      await load()
    } else {
      toast.error(res.data?.message || '删除失败')
    }
  } catch (e: any) {
    toast.error(e?.response?.data?.message || '删除失败')
  }
}

async function copy(text: string) {
  try {
    await copyText(text)
    toast.success('已复制')
  } catch {
    toast.error('复制失败，请选中令牌手动复制')
  }
}

function formatDate(s: string) {
  return s ? new Date(s).toLocaleString('zh-CN') : '—'
}

onMounted(load)
</script>

<style scoped>
.card { background: #fff; border-radius: 12px; padding: 24px; box-shadow: 0 1px 3px rgba(0,0,0,.05); }
.create-row, .link-row { display: flex; gap: 10px; }
.text-input { flex: 1; box-sizing: border-box; padding: 10px 12px; border: 1px solid #d1d5db; border-radius: 8px; font-size: 14px; }
.mono { font-family: ui-monospace, monospace; font-size: 13px; word-break: break-all; }
.btn-primary { padding: 10px 18px; background: #3b82f6; color: #fff; border: none; border-radius: 8px; cursor: pointer; white-space: nowrap; }
.btn-primary:disabled { opacity: .6; cursor: not-allowed; }
.btn-danger { padding: 6px 14px; background: #fff; color: #dc2626; border: 1px solid #fecaca; border-radius: 8px; cursor: pointer; }
.created-box { margin-top: 16px; background: #fffbeb; border: 1px solid #fde68a; border-radius: 8px; padding: 14px; }
.created-tip { font-size: 13px; color: #92400e; margin: 0 0 10px; }
.token-table { width: 100%; border-collapse: collapse; margin-top: 20px; font-size: 14px; }
.token-table th, .token-table td { text-align: left; padding: 10px 8px; border-bottom: 1px solid #f3f4f6; }
.token-table th { color: #6b7280; font-weight: 600; }
.actions { text-align: right; }
.empty { padding: 32px; text-align: center; color: #9ca3af; }
.hint { font-size: 12px; color: #9ca3af; margin-top: 16px; }
</style>
