<template>
  <PageLayout title="我的分享" description="管理已创建的图片分享链接（在「我的图片」中可新建分享）" icon-class="fa fa-share-alt">
    <div class="card">
      <div v-if="loading" class="empty"><i class="fa fa-spinner fa-spin mr-2"></i>加载中…</div>
      <div v-else-if="shares.length === 0" class="empty">暂无分享，去「我的图片」里选一张图创建吧</div>
      <table v-else class="share-table">
        <thead>
          <tr><th>图片</th><th>状态</th><th>查看</th><th>过期</th><th>创建时间</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="s in shares" :key="s.id">
            <td class="name-cell" :title="s.image_name">
              {{ s.image_name }}
              <span v-if="s.password_enabled" class="badge badge-lock"><i class="fa fa-lock"></i> 密码</span>
            </td>
            <td>
              <span class="badge" :class="statusClass(s)">{{ statusText(s) }}</span>
            </td>
            <td>{{ s.view_count }}{{ s.max_views > 0 ? ` / ${s.max_views}` : '' }}</td>
            <td>{{ s.expires_at ? formatDate(s.expires_at) : '永久' }}</td>
            <td>{{ formatDate(s.created_at) }}</td>
            <td class="actions">
              <button type="button" class="btn-sm" :disabled="isInvalid(s)" :title="isInvalid(s) ? '分享已失效，链接打不开' : ''" @click="copyLink(s)">复制链接</button>
              <button type="button" class="btn-sm" :disabled="isInvalid(s) && !s.is_active" :title="isInvalid(s) ? '已过期/次数用完，启用也无法恢复' : ''" @click="toggle(s)">{{ s.is_active ? '停用' : '启用' }}</button>
              <button type="button" class="btn-sm btn-danger" @click="remove(s)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </PageLayout>
</template>

<script setup lang="ts">
import { ref, onMounted } from 'vue'
import PageLayout from '../admin/PageLayout.vue'
import { shareAPI, type ShareItem } from '../../api'
import { copyText } from '../../utils/copy'
import { useMessage } from '../../composables/useMessage'

const { toast, confirm } = useMessage()
const shares = ref<ShareItem[]>([])
const loading = ref(false)

async function load() {
  loading.value = true
  try {
    const res = await shareAPI.listMine()
    shares.value = res.data?.status && Array.isArray(res.data.data) ? res.data.data : []
  } catch (e: any) {
    toast.error(e?.response?.data?.message || '加载分享失败')
  } finally {
    loading.value = false
  }
}

function statusText(s: ShareItem) {
  if (s.is_expired) return '已过期'
  if (s.max_views > 0 && s.view_count >= s.max_views) return '次数已用完'
  return s.is_active ? '有效' : '已停用'
}
/** 已过期或查看次数用完：链接已失效，启用/复制没有意义 */
function isInvalid(s: ShareItem) {
  return s.is_expired || (s.max_views > 0 && s.view_count >= s.max_views)
}
function statusClass(s: ShareItem) {
  return statusText(s) === '有效' ? 'badge-ok' : 'badge-off'
}
function shareUrl(s: ShareItem) {
  return `${window.location.origin}/share/${s.share_code}`
}
async function copyLink(s: ShareItem) {
  try {
    await copyText(shareUrl(s))
    toast.success('分享链接已复制')
  } catch {
    toast.error('复制失败，请手动复制链接')
  }
}
async function toggle(s: ShareItem) {
  try {
    const res = await shareAPI.setActive(s.id, !s.is_active)
    if (res.data?.status) {
      s.is_active = !s.is_active
      toast.success(s.is_active ? '已启用' : '已停用')
    } else {
      toast.error(res.data?.message || '操作失败')
    }
  } catch (e: any) {
    toast.error(e?.response?.data?.message || '操作失败')
  }
}
async function remove(s: ShareItem) {
  const ok = await confirm.danger(`确定删除「${s.image_name}」的分享吗？链接将立即失效。`, '删除分享')
  if (!ok) return
  try {
    const res = await shareAPI.remove(s.id)
    if (res.data?.status) {
      toast.success('已删除')
      await load()
    } else {
      toast.error(res.data?.message || '删除失败')
    }
  } catch (e: any) {
    toast.error(e?.response?.data?.message || '删除失败')
  }
}
function formatDate(s: string) {
  return s ? new Date(s).toLocaleString('zh-CN') : '—'
}
onMounted(load)
</script>

<style scoped>
.card { background: #fff; border-radius: 12px; padding: 24px; box-shadow: 0 1px 3px rgba(0,0,0,.05); overflow-x: auto; }
.share-table { width: 100%; border-collapse: collapse; font-size: 14px; min-width: 720px; }
.share-table th, .share-table td { text-align: left; padding: 10px 8px; border-bottom: 1px solid #f3f4f6; }
.share-table th { color: #6b7280; font-weight: 600; }
.name-cell { max-width: 220px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.badge { font-size: 12px; padding: 2px 8px; border-radius: 999px; background: #f3f4f6; color: #6b7280; }
.badge-ok { background: #ecfdf5; color: #047857; }
.badge-off { background: #fef2f2; color: #b91c1c; }
.badge-lock { background: #fffbeb; color: #b45309; margin-left: 6px; }
.actions { text-align: right; white-space: nowrap; }
.btn-sm:disabled { opacity: .45; cursor: not-allowed; }
.btn-sm { padding: 6px 12px; margin-left: 6px; background: #fff; border: 1px solid #d1d5db; border-radius: 8px; cursor: pointer; font-size: 13px; }
.btn-danger { color: #dc2626; border-color: #fecaca; }
.empty { padding: 32px; text-align: center; color: #9ca3af; }
</style>
