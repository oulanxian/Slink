<template>
  <div class="share-view">
    <div class="share-card">
      <h1 class="share-title"><i class="fa fa-share-alt mr-2"></i>图片分享</h1>

      <div v-if="loading" class="state"><i class="fa fa-spinner fa-spin mr-2"></i>加载中…</div>

      <div v-else-if="needPassword" class="password-box">
        <p class="state">该分享受密码保护</p>
        <div class="link-row">
          <input v-model="password" type="password" class="text-input" placeholder="输入访问密码" @keyup.enter="load" />
          <button type="button" class="btn-primary" :disabled="busy || !password" @click="load">查看</button>
        </div>
        <p v-if="error" class="error-text">{{ error }}</p>
      </div>

      <div v-else-if="error" class="state error-text">{{ error }}</div>

      <template v-else-if="image">
        <img :src="imageUrl" :alt="image.origin_name" class="share-img" />
        <p class="share-name">{{ image.origin_name }}</p>
        <div class="link-row">
          <input :value="imageUrl" readonly class="text-input" @focus="($event.target as HTMLInputElement).select()" />
          <button type="button" class="btn-primary" @click="copy">复制直链</button>
        </div>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { shareAPI } from '../../api'
import { copyText } from '../../utils/copy'
import { useMessage } from '../../composables/useMessage'

const route = useRoute()
const { toast } = useMessage()
const loading = ref(true)
const busy = ref(false)
const needPassword = ref(false)
const password = ref('')
const error = ref('')
const image = ref<any>(null)

const imageUrl = computed(() => String(image.value?.links?.url || '').replace(/\\/g, '/'))

async function load() {
  busy.value = true
  error.value = ''
  try {
    const res = await shareAPI.view(String(route.params.code || ''), password.value || undefined)
    if (res.data?.status) {
      image.value = res.data.data?.image
      needPassword.value = false
    } else {
      error.value = res.data?.message || '分享不存在或已失效'
    }
  } catch (e: any) {
    const data = e?.response?.data
    if (data?.data?.password_required || data?.message === '需要密码') {
      needPassword.value = true
      if (password.value) error.value = '密码错误'
    } else if (e?.response?.status === 401) {
      needPassword.value = true
      error.value = data?.message || '密码错误'
    } else {
      error.value = data?.message || '分享不存在或已失效'
    }
  } finally {
    loading.value = false
    busy.value = false
  }
}

async function copy() {
  try {
    await copyText(imageUrl.value)
    toast.success('直链已复制')
  } catch {
    toast.error('复制失败，请长按/选中直链手动复制')
  }
}

onMounted(load)
</script>

<style scoped>
.share-view { min-height: 100vh; background: #f5f5f5; display: flex; align-items: flex-start; justify-content: center; padding: 40px 16px; box-sizing: border-box; }
.share-card { background: #fff; border-radius: 12px; padding: 28px; width: 100%; max-width: 760px; box-shadow: 0 1px 3px rgba(0,0,0,.06); text-align: center; }
.share-title { font-size: 20px; font-weight: 700; color: #1f2937; margin: 0 0 20px; }
.state { color: #6b7280; padding: 24px 0; }
.error-text { color: #dc2626; }
.share-img { max-width: 100%; max-height: 70vh; object-fit: contain; border-radius: 8px; }
.share-name { color: #4b5563; font-size: 14px; margin: 14px 0; word-break: break-all; }
.link-row { display: flex; gap: 10px; max-width: 520px; margin: 0 auto; }
.text-input { flex: 1; box-sizing: border-box; padding: 10px 12px; border: 1px solid #d1d5db; border-radius: 8px; font-size: 14px; }
.btn-primary { padding: 10px 18px; background: #3b82f6; color: #fff; border: none; border-radius: 8px; cursor: pointer; white-space: nowrap; }
.btn-primary:disabled { opacity: .6; cursor: not-allowed; }
</style>
