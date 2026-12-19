<template>
  <div class="font-inter bg-neutral-100 text-neutral-800 min-h-screen flex relative">
    <!-- 移动端遮罩层 -->
    <div
      v-if="isMobileMenuOpen"
      class="mobile-overlay"
      @click="closeMobileMenu"
    ></div>

    <!-- 左侧侧边栏 -->
    <aside class="sidebar" :class="{ 'sidebar-mobile-open': isMobileMenuOpen }">
        <div class="sidebar-header">
        <div class="flex items-center space-x-2">
          <i class="fa fa-cloud text-primary text-xl"></i>
          <span class="font-bold text-lg sidebar-title">图床</span>
        </div>
      </div>
      
      <ul class="sidebar-nav">
        <li class="nav-item" :class="{ active: $route.name === 'admin-upload' }">
          <router-link to="/admin" class="flex items-center">
            <i class="fa fa-cloud-upload mr-3"></i>
            <span>上传图片</span>
          </router-link>
        </li>
        <li class="nav-item" :class="{ active: $route.name === 'admin-watermark' }">
          <router-link to="/admin/watermark" class="flex items-center">
            <i class="fa fa-tint mr-3"></i>
            <span>图片水印</span>
          </router-link>
        </li>
        <li class="nav-item" :class="{ active: $route.name === 'admin-dashboard' }">
          <router-link to="/admin/dashboard" class="flex items-center">
            <i class="fa fa-tachometer mr-3"></i>
            <span>仪表盘</span>
          </router-link>
        </li>
        <li class="nav-item" :class="{ active: $route.name === 'admin-images' }">
          <router-link to="/admin/images" class="flex items-center">
            <i class="fa fa-image mr-3"></i>
            <span>我的图片</span>
          </router-link>
        </li>
        <li class="nav-item" :class="{ active: $route.name === 'admin-photos' }">
          <router-link to="/admin/photos" class="flex items-center">
            <i class="fa fa-camera mr-3"></i>
            <span>照片</span>
          </router-link>
        </li>
        <li class="nav-item" :class="{ active: $route.name === 'admin-tokens' }">
          <router-link to="/admin/tokens" class="flex items-center">
            <i class="fa fa-key mr-3"></i>
            <span>访问令牌</span>
          </router-link>
        </li>
        <li class="nav-item" :class="{ active: $route.name === 'admin-shares' }">
          <router-link to="/admin/shares" class="flex items-center">
            <i class="fa fa-share-alt mr-3"></i>
            <span>我的分享</span>
          </router-link>
        </li>
        <li class="nav-item" :class="{ active: $route.name === 'admin-basic-settings' }">
          <router-link to="/admin/basic-settings" class="flex items-center">
            <i class="fa fa-cog mr-3"></i>
            <span>偏好设置</span>
          </router-link>
        </li>
        <li class="nav-item" :class="{ active: $route.name === 'admin-api-reference' }">
          <router-link to="/admin/api-reference" class="flex items-center">
            <i class="fa fa-book mr-3"></i>
            <span>开放 API</span>
          </router-link>
        </li>

        <template v-if="userStore.isAdmin">
          <li class="nav-divider">
            <span class="divider-text">系统</span>
          </li>

          <li class="nav-item" :class="{ active: $route.name === 'admin-users' || $route.name === 'admin-users-create' || $route.name === 'admin-users-edit' }">
            <router-link to="/admin/users" class="flex items-center">
              <i class="fa fa-users mr-3"></i>
              <span>用户管理</span>
            </router-link>
          </li>
          <li class="nav-item" :class="{ active: $route.name === 'admin-image-management' }">
            <router-link to="/admin/image-management" class="flex items-center">
              <i class="fa fa-cogs mr-3"></i>
              <span>图片管理</span>
            </router-link>
          </li>
          <li class="nav-item" :class="{ active: $route.name === 'admin-console' }">
            <router-link to="/admin/console" class="flex items-center">
              <i class="fa fa-terminal mr-3"></i>
              <span>控制台</span>
            </router-link>
          </li>
          <li class="nav-item" :class="{ active: $route.name === 'admin-upload-policy' }">
            <router-link to="/admin/upload-policy" class="flex items-center">
              <i class="fa fa-upload mr-3"></i>
              <span>上传策略</span>
            </router-link>
          </li>
          <li class="nav-item" :class="{ active: $route.name === 'admin-settings' }">
            <router-link to="/admin/settings" class="flex items-center">
              <i class="fa fa-cogs mr-3"></i>
              <span>系统设置</span>
            </router-link>
          </li>
          <li class="nav-item" :class="{ active: $route.name === 'admin-storage' || $route.name === 'admin-storage-create' || $route.name === 'admin-storage-edit' }">
            <router-link to="/admin/storage" class="flex items-center">
              <i class="fa fa-database mr-3"></i>
              <span>储存策略</span>
            </router-link>
          </li>
          <li class="nav-item" :class="{ active: $route.name === 'admin-plugins' }">
            <router-link to="/admin/plugins" class="flex items-center">
              <i class="fa fa-puzzle-piece mr-3"></i>
              <span>插件</span>
            </router-link>
          </li>
        </template>
      </ul>
      
      <div class="sidebar-footer">
        <div class="text-sm font-medium mb-2">容量使用</div>
        <div class="progress">
          <div class="progress-bar" :style="{ width: storageUsage + '%' }"></div>
        </div>
        <div class="text-xs text-neutral-500 mt-1">
          {{ usedStorage }} / {{ totalStorage }}<span v-if="storagePercentText">（{{ storagePercentText }}）</span>
        </div>
      </div>
    </aside>

    <!-- 主要内容区 -->
    <div class="main-content" :class="{ 'main-content-mobile': isMobile }">
      <!-- 顶部导航栏 -->
      <header class="header" :class="{ 'header-hidden-mobile': isMobile && (!isSecondaryRoute || $route.name === 'admin-me') }">
        <!-- 汉堡菜单按钮 - 只在移动端显示 -->
        <router-link v-if="isMobile && isSecondaryRoute && $route.name !== 'admin-me'" to="/admin/me" class="mobile-back-btn">
          <i class="fa fa-angle-left"></i>
        </router-link>

        <div class="header-title">
          <i class="fa fa-cloud-upload mr-2"></i>
          {{ pageTitle }}
        </div>
        <div class="header-user">
          <span v-if="!isMobile" class="user-info">
            <i class="fa fa-user mr-1"></i>
            {{ userStore.userName || userStore.userAccount }}
          </span>
          <span class="user-role">
            <i class="fa fa-shield mr-1"></i>
            {{ userStore.isAdmin ? '管理员' : '用户' }}
          </span>
          <button @click="handleLogout" class="logout-btn">
            <i class="fa fa-sign-out mr-1"></i>
            <span class="logout-text">退出</span>
          </button>
        </div>
      </header>

      <!-- 主要内容 -->
      <main class="main">
        <router-view v-slot="{ Component }">
          <transition name="page" mode="out-in">
            <component :is="Component" :key="$route.name" />
          </transition>
        </router-view>
      </main>
    </div>

    <!-- 移动端底部导航：极简四项，管理入口全收进「我的」 -->
    <nav v-if="isMobile" class="mobile-tabbar">
      <router-link to="/admin/photos" class="tab-item" :class="{ active: $route.name === 'admin-photos' }">
        <i class="fa fa-camera"></i><span>照片</span>
      </router-link>
      <router-link to="/admin" class="tab-item" :class="{ active: $route.name === 'admin-upload' }">
        <i class="fa fa-cloud-upload"></i><span>上传</span>
      </router-link>
      <router-link to="/admin/images" class="tab-item" :class="{ active: $route.name === 'admin-images' }">
        <i class="fa fa-image"></i><span>图库</span>
      </router-link>
      <router-link to="/admin/me" class="tab-item" :class="{ active: isSecondaryRoute }">
        <i class="fa fa-user-circle-o"></i><span>我的</span>
      </router-link>
    </nav>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { userAPI } from '../api'
import { useUserStore } from '../stores/user'

const route = useRoute()
const userStore = useUserStore()

// 移动端菜单状态
const isMobileMenuOpen = ref(false)
const isMobile = ref(false)

const usedStorage = ref('—')
const totalStorage = ref('—')
const storageUsage = ref(0)
const storagePercentText = ref('')

/**
 * 容量统一按字节计算，避免单位混算：
 * - 后端 user.capacity 单位是字节（model/user.go，0=无限制）
 * - 后端 dashboard.used_size_mb 单位是 MB（api/image.go SUM(size 字节)/1048576）
 * 此前已用按 MB、总量按字节分别格式化再拼百分比，小用量时 Math.round
 * 还会把百分比打成 0%，看起来像算错。现在先都换成字节再算。
 */
function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)))
  const v = bytes / Math.pow(1024, i)
  return `${v >= 100 ? v.toFixed(0) : v.toFixed(2)} ${units[i]}`
}

async function loadSidebarUsage() {
  try {
    // 并行获取用户信息和仪表盘数据
    const [infoRes, dashRes] = await Promise.all([
      userAPI.getUserInfo().catch(() => null),
      userAPI.getDashboardData().catch(() => null)
    ])

    // 解析用户容量（getUserInfo 返回 { user: { capacity, ... }, config, strategies }）
    let capBytes = 0
    if (infoRes?.data?.status) {
      const user = (infoRes.data.data as any)?.user
      if (user?.capacity !== undefined) {
        capBytes = Number(user.capacity) || 0
      }
    }
    totalStorage.value = capBytes > 0 ? formatBytes(capBytes) : '无限制'

    // 解析已用存储：优先后端字节字段，没有则把 used_size_mb 换回字节
    if (dashRes?.data?.status && dashRes.data.data?.dashboard) {
      const dash = dashRes.data.data.dashboard as any
      const usedBytes = Number(dash.used_size_bytes) > 0
        ? Number(dash.used_size_bytes)
        : (Number(dash.used_size_mb) || 0) * 1024 * 1024
      usedStorage.value = formatBytes(usedBytes)
      if (capBytes > 0) {
        const pct = Math.min(100, (usedBytes / capBytes) * 100)
        // 百分比保留一位小数；有用量时进度条至少露一点，不再显示假 0%
        storagePercentText.value = `${pct.toFixed(1)}%`
        storageUsage.value = usedBytes > 0 ? Math.max(1, pct) : 0
      } else {
        // 无限制时不按假分母算百分比
        storagePercentText.value = ''
        storageUsage.value = 0
      }
    }
  } catch {
    // 静默失败
  }
}

// 窗口大小监听
const updateMobileStatus = () => {
  isMobile.value = window.innerWidth < 768
}

// 计算页面标题
const pageTitle = computed(() => {
  switch (route.name) {
    case 'admin-dashboard':
      return '仪表盘'
    case 'admin-images':
      return '图库'
    case 'admin-me':
      return '我的'
    case 'admin-photos':
      return '照片'
    case 'admin-plugins':
      return '插件'
    case 'admin-tokens':
      return '访问令牌'
    case 'admin-shares':
      return '我的分享'
    case 'admin-basic-settings':
      return '偏好设置'
    case 'admin-api-reference':
      return '开放 API 说明'
    case 'admin-upload':
      return '上传图片'
    case 'admin-watermark':
      return '图片水印'
    case 'admin-image-management':
      return '图片管理'
    case 'admin-console':
      return '系统控制台'
    case 'admin-upload-policy':
      return '上传策略'
    case 'admin-users':
      return '用户管理'
    case 'admin-users-create':
      return '创建用户'
    case 'admin-users-edit':
      return '编辑用户'
    case 'admin-settings':
      return '系统设置'
    case 'admin-storage':
    case 'admin-storage-create':
    case 'admin-storage-edit':
      return '储存策略'
    default:
      return '上传图片'
  }
})

// 退出登录处理
const handleLogout = () => {
  userStore.logout()
  window.location.href = '/'
}

// 移动端菜单方法
const toggleMobileMenu = () => {
  isMobileMenuOpen.value = !isMobileMenuOpen.value
}

const closeMobileMenu = () => {
  isMobileMenuOpen.value = false
}

// 底栏四项之外的页面归「我的」高亮
const isSecondaryRoute = computed(() =>
  !['admin-upload', 'admin-photos', 'admin-images'].includes(String(route.name))
)

// 抽屉手势：左边缘右滑打开，抽屉内左滑关闭（App 式控制）
let touchStartX = 0
let touchStartY = 0
const onTouchStart = (e: TouchEvent) => {
  touchStartX = e.touches[0].clientX
  touchStartY = e.touches[0].clientY
}
const onTouchEnd = (e: TouchEvent) => {
  if (!isMobile.value) return
  const dx = e.changedTouches[0].clientX - touchStartX
  const dy = e.changedTouches[0].clientY - touchStartY
  if (Math.abs(dx) < 60 || Math.abs(dx) < Math.abs(dy) * 1.5) return
  if (!isMobileMenuOpen.value && touchStartX < 28 && dx > 0) isMobileMenuOpen.value = true
  else if (isMobileMenuOpen.value && dx < 0) isMobileMenuOpen.value = false
}

// 生命周期
onMounted(() => {
  // Font Awesome 已在 main.ts 本地打包引入

  // 初始化移动端状态
  updateMobileStatus()

  // 监听窗口大小变化
  window.addEventListener('resize', updateMobileStatus)
  window.addEventListener('touchstart', onTouchStart, { passive: true })
  window.addEventListener('touchend', onTouchEnd, { passive: true })

  loadSidebarUsage()
})

onUnmounted(() => {
  window.removeEventListener('resize', updateMobileStatus)
  window.removeEventListener('touchstart', onTouchStart)
  window.removeEventListener('touchend', onTouchEnd)
})

watch(() => route.name, () => {
  closeMobileMenu()
  if (userStore.isLoggedIn) loadSidebarUsage()
})
watch(() => userStore.usageVersion, () => {
  if (userStore.isLoggedIn) loadSidebarUsage()
})
</script>

<style scoped>
/* 页面切换过渡（App 式淡入上移） */
.page-enter-active { transition: opacity 0.18s ease, transform 0.18s ease; }
.page-leave-active { transition: opacity 0.12s ease; }
.page-enter-from { opacity: 0; transform: translateY(8px); }
.page-leave-to { opacity: 0; }
@media (prefers-reduced-motion: reduce) {
  .page-enter-active, .page-leave-active { transition: none; }
}

/* 移动端遮罩层 */
.mobile-overlay {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background-color: rgba(0, 0, 0, 0.5);
  z-index: 25;
}

/* 侧边栏样式 */
.sidebar {
  width: 240px;
  background-color: #fff;
  box-shadow: 0 0 8px rgba(0,0,0,0.05);
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  height: 100vh;
  position: fixed;
  left: 0;
  top: 0;
  z-index: 30;
  transform: translateX(-100%);
  transition: transform 0.32s cubic-bezier(0.32, 0.72, 0, 1);
  height: 100dvh;
  padding-top: env(safe-area-inset-top);
  padding-bottom: env(safe-area-inset-bottom);
}

.sidebar-mobile-open {
  transform: translateX(0);
}

.sidebar-header {
  padding: 20px;
  font-size: 18px;
  font-weight: bold;
  color: #333;
  border-bottom: 1px solid #eee;
}

.sidebar-nav {
  list-style: none;
  flex: 1;
  overflow-y: auto;
}

.nav-item {
  color: #555;
  transition: all 0.3s ease;
  font-size: 14px;
  border-left: 3px solid transparent;
}

.nav-item:hover {
  background-color: #f8f9fa;
  color: #3b82f6;
}

.nav-item.active {
  background-color: #eff6ff;
  color: #3b82f6;
  font-weight: 500;
  border-left-color: #3b82f6;
}

.nav-item i {
  width: 16px;
  text-align: center;
}

.nav-item a {
  color: inherit;
  text-decoration: none;
  display: flex;
  align-items: center;
  width: 100%;
  padding: 12px 20px;
  cursor: pointer;
}

/* 分隔线样式 */
.nav-divider {
  padding: 16px 20px 8px 20px;
  border-bottom: 1px solid #e5e7eb;
  margin-bottom: 8px;
}

.divider-text {
  font-size: 12px;
  font-weight: 600;
  color: #9ca3af;
  text-transform: uppercase;
  letter-spacing: 0.5px;
}

.sidebar-footer {
  padding: 15px 20px;
  border-top: 1px solid #eee;
  background-color: #f8f9fa;
}

.progress {
  width: 100%;
  height: 6px;
  background-color: #e5e7eb;
  border-radius: 3px;
  overflow: hidden;
  margin: 8px 0;
}

.progress-bar {
  height: 100%;
  background-color: #3b82f6;
  border-radius: 3px;
  transition: width 0.3s ease;
}

/* 主内容区样式 */
.main-content {
  flex: 1;
  margin-left: 240px;
  display: flex;
  flex-direction: column;
  min-height: 100vh;
  transition: margin-left 0.3s ease;
}

.main-content-mobile {
  margin-left: 0;
}

/* 顶部导航栏 */
.header {
  background-color: #fff;
  border-bottom: 1px solid #e5e7eb;
  padding: 0 24px;
  height: 64px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  box-shadow: 0 1px 3px rgba(0,0,0,0.05);
}

/* 汉堡菜单按钮 */
.mobile-menu-btn {
  background: none;
  border: none;
  font-size: 20px;
  color: #6b7280;
  cursor: pointer;
  padding: 8px;
  border-radius: 6px;
  transition: all 0.2s ease;
  margin-right: 12px;
}

.mobile-menu-btn:hover {
  background-color: #f3f4f6;
  color: #374151;
}

.header-title {
  font-size: 18px;
  font-weight: 600;
  color: #374151;
  display: flex;
  align-items: center;
}

.header-user {
  display: flex;
  align-items: center;
  gap: 16px;
}

.user-info, .user-role {
  font-size: 14px;
  color: #6b7280;
  display: flex;
  align-items: center;
}

.logout-btn {
  background-color: #ef4444;
  color: white;
  border: none;
  padding: 8px 16px;
  border-radius: 6px;
  font-size: 14px;
  cursor: pointer;
  transition: all 0.2s ease;
  display: flex;
  align-items: center;
}

.logout-text {
  display: inline;
}

.logout-btn:hover {
  background-color: #dc2626;
  transform: translateY(-1px);
}

.logout-btn:active {
  transform: translateY(0);
}

/* 主要内容 */
.main {
  flex: 1;
  padding: 32px;
  background-color: #f9fafb;
  min-height: calc(100vh - 64px);
  max-width: 1400px;
  margin: 0 auto;
  width: 100%;
}

/* 桌面端样式 */
@media (min-width: 769px) {
  .sidebar {
    transform: translateX(0); /* 桌面端始终显示 */
  }

  .mobile-menu-btn {
    display: none; /* 桌面端隐藏汉堡菜单 */
  }
}

/* 响应式设计 */
@media (max-width: 768px) {
  .sidebar {
    transform: translateX(-100%);
    width: 280px; /* 移动端抽屉宽度 */
  }

  .sidebar-mobile-open {
    transform: translateX(0);
  }

  .sidebar-title {
    display: block !important; /* 确保标题在移动端显示 */
  }

  .main-content {
    margin-left: 0;
    min-width: 0;
    max-width: 100vw;
  }

  .header {
    padding: env(safe-area-inset-top) 12px 0;
    height: calc(56px + env(safe-area-inset-top));
    position: sticky;
    top: 0;
    z-index: 15;
  }
  .mobile-menu-btn {
    min-width: 44px;
    min-height: 44px;
    margin-right: 4px;
  }
  .logout-btn {
    min-width: 44px;
    min-height: 44px;
    justify-content: center;
  }
  .nav-item a {
    min-height: 48px;
    font-size: 15px;
  }

  .header-title {
    font-size: 16px;
  }

  .user-info {
    display: none; /* 在移动端隐藏分区信息 */
  }

  .user-role {
    font-size: 12px;
  }

  .logout-text {
    display: none; /* 在移动端隐藏退出按钮文本 */
  }

  .logout-btn {
    padding: 8px;
    min-width: 36px;
  }

  .header-hidden-mobile { display: none; }
  .mobile-back-btn {
    min-width: 44px; min-height: 44px; display: flex; align-items: center; justify-content: center;
    font-size: 26px; color: #374151; text-decoration: none; margin-right: 2px;
  }
  .header-user .user-role, .header-user .logout-btn { display: none; }
  .main {
    padding: calc(10px + env(safe-area-inset-top)) 12px 16px;
    /* 给底部导航留出空间，避免内容被遮住（含刘海屏 safe-area） */
    padding-bottom: calc(72px + env(safe-area-inset-bottom));
  }
}

/* 移动端底部导航 */
.mobile-tabbar {
  position: fixed;
  left: 0;
  right: 0;
  bottom: 0;
  height: calc(56px + env(safe-area-inset-bottom));
  background-color: #fff;
  border-top: 1px solid #e5e7eb;
  display: flex;
  z-index: 20;
  padding-bottom: env(safe-area-inset-bottom);
}
.tab-item {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  font-size: 11px;
  color: #6b7280;
  text-decoration: none;
}
.tab-item i {
  font-size: 18px;
}
.tab-item.active {
  color: #3b82f6;
}
.tab-btn {
  background: none;
  border: none;
  cursor: pointer;
  font-family: inherit;
  padding: 0;
}
.tab-item:active {
  opacity: 0.6;
}

/* 滚动条样式 */
.sidebar-nav::-webkit-scrollbar {
  width: 4px;
}

.sidebar-nav::-webkit-scrollbar-track {
  background: transparent;
}

.sidebar-nav::-webkit-scrollbar-thumb {
  background: #d1d5db;
  border-radius: 2px;
}

.sidebar-nav::-webkit-scrollbar-thumb:hover {
  background: #9ca3af;
}
</style>