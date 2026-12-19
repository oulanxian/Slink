<template>
  <div class="share-overlay" @click.self="$emit('close')">
    <div class="share-dialog" role="dialog" aria-modal="true">
      <h3 class="share-title"><i class="fa fa-share-alt mr-2"></i>分享图片</h3>
      <p class="share-name" :title="imageName">{{ imageName }}</p>

      <template v-if="!createdUrl">
        <label class="field-label">访问密码（可选）</label>
        <input v-model="password" type="text" class="field-input" placeholder="留空表示无密码" autocomplete="off" />
        <div class="field-row">
          <div class="field-col">
            <label class="field-label">有效期（小时，0=永久）</label>
            <input v-model.number="expiresIn" type="number" min="0" step="1" class="field-input" />
          </div>
          <div class="field-col">
            <label class="field-label">最大查看次数（0=不限）</label>
            <input v-model.number="maxViews" type="number" min="0" step="1" class="field-input" />
          </div>
        </div>
        <div class="share-actions">
          <button type="button" class="btn-cancel" @click="$emit('close')">取消</button>
          <button type="button" class="btn-save" :disabled="busy" @click="create">
            {{ busy ? '创建中…' : '创建分享' }}
          </button>
        </div>
      </template>

      <template v-else>
        <label class="field-label">分享链接</label>
        <div class="link-row">
          <input :value="createdUrl" readonly class="field-input" @focus="($event.target as HTMLInputElement).select()" />
          <button type="button" class="btn-save" @click="copy(createdUrl)">复制</button>
        </div>
        <p v-if="password" class="share-hint">访问密码：{{ password }}（请与链接分开告知对方）</p>
        <div class="share-actions">
          <button type="button" class="btn-cancel" @click="$emit('close')">完成</button>
        </div>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { shareAPI } from '../../api'
import { copyText } from '../../utils/copy'
import { useMessage } from '../../composables/useMessage'

const props = defineProps<{ imageId: number; imageName: string }>()
const emit = defineEmits<{ (e: 'close'): void; (e: 'created'): void }>()
const { toast } = useMessage()

const password = ref('')
const expiresIn = ref(0)
const maxViews = ref(0)
const busy = ref(false)
const createdUrl = ref('')

/** 后端 share_url 可能不带协议，统一补全为当前站点绝对地址 */
function absoluteShareUrl(raw: string, code?: string): string {
  if (code) return `${window.location.origin}/share/${code}`
  if (!raw) return ''
  if (/^https?:\/\//i.test(raw)) return raw
  return `${window.location.protocol}//${raw.replace(/^\/+/, '')}`
}

async function create() {
  if (busy.value) return
  if (!Number.isInteger(expiresIn.value) || !Number.isInteger(maxViews.value)) {
    toast.warning('有效期和查看次数必须是整数')
    return
  }
  if (expiresIn.value < 0 || maxViews.value < 0) {
    toast.warning('有效期和查看次数不能为负数')
    return
  }
  busy.value = true
  try {
    const res = await shareAPI.create({
      image_id: props.imageId,
      password: password.value || undefined,
      expires_in: expiresIn.value || 0,
      max_views: maxViews.value || 0,
    })
    if (res.data?.status) {
      createdUrl.value = absoluteShareUrl(res.data.data?.share_url || '', res.data.data?.share_code)
      toast.success('分享已创建')
      emit('created')
    } else {
      toast.error(res.data?.message || '创建分享失败')
    }
  } catch (e: any) {
    toast.error(e?.response?.data?.message || e?.response?.data?.error || '创建分享失败')
  } finally {
    busy.value = false
  }
}

async function copy(text: string) {
  try {
    await copyText(text)
    toast.success('链接已复制')
  } catch {
    toast.error('复制失败，请长按/选中链接手动复制')
  }
}
</script>

<style scoped>
.share-overlay { position: fixed; inset: 0; background: rgba(0,0,0,.45); display: flex; align-items: center; justify-content: center; z-index: 60; padding: 16px; }
.share-dialog { background: #fff; border-radius: 12px; padding: 24px; width: 100%; max-width: 440px; box-shadow: 0 12px 32px rgba(0,0,0,.18); }
.share-title { font-size: 17px; font-weight: 700; color: #1f2937; margin: 0 0 4px; }
.share-name { font-size: 13px; color: #6b7280; margin: 0 0 16px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.field-label { display: block; font-size: 13px; color: #4b5563; margin: 12px 0 6px; }
.field-input { width: 100%; box-sizing: border-box; padding: 10px 12px; border: 1px solid #d1d5db; border-radius: 8px; font-size: 14px; }
.field-row { display: flex; gap: 12px; }
.field-col { flex: 1; }
.link-row { display: flex; gap: 8px; }
.link-row .field-input { flex: 1; }
.share-hint { font-size: 12px; color: #b45309; margin-top: 10px; }
.share-actions { display: flex; justify-content: flex-end; gap: 10px; margin-top: 20px; }
.btn-cancel { padding: 9px 18px; border: 1px solid #d1d5db; background: #fff; border-radius: 8px; cursor: pointer; }
.btn-save { padding: 9px 18px; border: none; background: #3b82f6; color: #fff; border-radius: 8px; cursor: pointer; white-space: nowrap; }
.btn-save:disabled { opacity: .6; cursor: not-allowed; }
</style>
