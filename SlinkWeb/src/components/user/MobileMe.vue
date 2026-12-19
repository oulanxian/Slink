<template>
  <div class="me-page">
    <div class="me-head">
      <div class="me-avatar">{{ initial }}</div>
      <div class="me-id">
        <div class="me-name">{{ userStore.userName || userStore.userAccount || '我' }}</div>
        <div class="me-sub">{{ userStore.userAccount }}<span v-if="userStore.isAdmin"> · 管理员</span></div>
      </div>
    </div>

    <div class="me-card">
      <div class="me-cap-row"><span>容量</span><span class="me-cap-num">{{ usedText }} / {{ totalText }}</span></div>
      <div class="me-progress"><div class="me-progress-bar" :style="{ width: pct + '%' }"></div></div>
    </div>

    <nav class="me-list">
      <router-link v-for="e in entries" :key="e.to" :to="e.to" class="me-item">
        <i :class="e.icon"></i><span>{{ e.label }}</span><i class="fa fa-angle-right me-arrow"></i>
      </router-link>
    </nav>

    <template v-if="userStore.isAdmin">
      <div class="me-group">管理</div>
      <nav class="me-list">
        <router-link v-for="e in adminEntries" :key="e.to" :to="e.to" class="me-item">
          <i :class="e.icon"></i><span>{{ e.label }}</span><i class="fa fa-angle-right me-arrow"></i>
        </router-link>
      </nav>
    </template>

    <button type="button" class="me-logout" @click="logout">退出登录</button>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { userAPI } from '../../api'
import { useUserStore } from '../../stores/user'

const userStore = useUserStore()
const initial = computed(() => (userStore.userName || userStore.userAccount || '我').slice(0, 1).toUpperCase())
const usedText = ref('—')
const totalText = ref('—')
const pct = ref(0)

const entries = [
  { to: '/admin/dashboard', label: '仪表盘', icon: 'fa fa-tachometer' },
  { to: '/admin/shares', label: '我的分享', icon: 'fa fa-share-alt' },
  { to: '/admin/watermark', label: '图片水印', icon: 'fa fa-tint' },
  { to: '/admin/tokens', label: '访问令牌', icon: 'fa fa-key' },
  { to: '/admin/basic-settings', label: '偏好设置', icon: 'fa fa-cog' },
  { to: '/admin/api-reference', label: '开放 API', icon: 'fa fa-book' },
]
const adminEntries = [
  { to: '/admin/plugins', label: '插件', icon: 'fa fa-puzzle-piece' },
  { to: '/admin/console', label: '控制台', icon: 'fa fa-terminal' },
  { to: '/admin/settings', label: '系统设置', icon: 'fa fa-cogs' },
  { to: '/admin/storage', label: '储存策略', icon: 'fa fa-database' },
  { to: '/admin/upload-policy', label: '上传策略', icon: 'fa fa-upload' },
  { to: '/admin/users', label: '用户管理', icon: 'fa fa-users' },
  { to: '/admin/image-management', label: '图片管理', icon: 'fa fa-picture-o' },
]

function fmt(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const u = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(u.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)))
  return `${(bytes / Math.pow(1024, i)).toFixed(2)} ${u[i]}`
}

onMounted(async () => {
  try {
    const [info, dash] = await Promise.all([
      userAPI.getUserInfo().catch(() => null),
      userAPI.getDashboardData().catch(() => null),
    ])
    let cap = 0
    if (info?.data?.status) cap = Number((info.data.data as any)?.user?.capacity) || 0
    totalText.value = cap > 0 ? fmt(cap) : '无限制'
    if (dash?.data?.status && dash.data.data?.dashboard) {
      const d = dash.data.data.dashboard as any
      const used = Number(d.used_size_bytes) > 0 ? Number(d.used_size_bytes) : (Number(d.used_size_mb) || 0) * 1048576
      usedText.value = fmt(used)
      pct.value = cap > 0 ? Math.min(100, (used / cap) * 100) : 0
    }
  } catch { /* 静默 */ }
})

const logout = () => {
  userStore.logout()
  window.location.href = '/'
}
</script>

<style scoped>
.me-page { max-width: 560px; margin: 0 auto; padding: 8px 4px 24px; }
.me-head { display: flex; align-items: center; gap: 14px; padding: 12px 4px 20px; }
.me-avatar {
  width: 56px; height: 56px; border-radius: 50%; flex: 0 0 auto;
  background: #eff6ff; color: #3b82f6; font-size: 24px; font-weight: 700;
  display: flex; align-items: center; justify-content: center;
}
.me-name { font-size: 19px; font-weight: 700; color: #111827; }
.me-sub { font-size: 13px; color: #9ca3af; margin-top: 2px; }
.me-card { background: #fff; border-radius: 14px; padding: 16px; margin-bottom: 18px; }
.me-cap-row { display: flex; justify-content: space-between; font-size: 14px; color: #374151; }
.me-cap-num { color: #6b7280; }
.me-progress { height: 6px; background: #e5e7eb; border-radius: 3px; overflow: hidden; margin-top: 10px; }
.me-progress-bar { height: 100%; background: #3b82f6; border-radius: 3px; transition: width .3s; }
.me-group { font-size: 13px; color: #9ca3af; margin: 18px 4px 8px; }
.me-list { background: #fff; border-radius: 14px; overflow: hidden; }
.me-item {
  display: flex; align-items: center; gap: 12px; min-height: 52px;
  padding: 0 16px; color: #1f2937; font-size: 15px; text-decoration: none;
  border-bottom: 1px solid #f3f4f6;
}
.me-item:last-child { border-bottom: none; }
.me-item:active { background: #f9fafb; }
.me-item > i:first-child { width: 20px; text-align: center; color: #6b7280; }
.me-item span { flex: 1; }
.me-arrow { color: #d1d5db; }
.me-logout {
  width: 100%; margin-top: 22px; min-height: 50px; border: none; border-radius: 14px;
  background: #fff; color: #dc2626; font-size: 15px; cursor: pointer;
}
</style>
