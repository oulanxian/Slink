<template>
  <div class="font-inter bg-neutral-100 text-neutral-800 min-h-screen flex flex-col relative" :class="{ 'guest-home': !isLoggedIn }">
    <!-- 顶部导航栏 -->
    <header class="home-header bg-white shadow-sm sticky top-0 z-40">
      <div class="container mx-auto px-4">
        <nav class="flex items-center justify-between h-12">
          <!-- Logo和品牌 -->
          <div class="flex items-center space-x-2">
            <img :src="logoImage" alt="Slink Logo" class="h-6 w-auto">
            <span class="font-bold text-base">{{ siteName }}</span>
          </div>
          
          <!-- 用户区域 -->
          <div class="flex items-center space-x-3">
            <template v-if="!isLoggedIn">
              <button 
                @click="openModal" 
                class="px-3 py-1.5 bg-primary text-white rounded-lg hover:bg-primary/90 transition-colors flex items-center text-sm"
              >
                <i class="fa fa-sign-in mr-1.5"></i>
                <span>登录</span>
              </button>
            </template>
            <template v-else>
              <div class="flex items-center space-x-2">
                <span class="text-sm text-neutral-600">
                  <i class="fa fa-user mr-1"></i>
                  {{ userName }}
                </span>
                <button 
                  @click="handleLogout" 
                  class="px-3 py-1.5 bg-neutral-200 text-neutral-700 rounded-lg hover:bg-neutral-300 transition-colors flex items-center text-sm"
                >
                  <i class="fa fa-sign-out mr-1.5"></i>
                  <span>退出</span>
                </button>
              </div>
            </template>
            <button class="md:hidden text-neutral-600">
              <i class="fa fa-bars"></i>
            </button>
          </div>
        </nav>
      </div>
    </header>


    <!-- 移动端未登录落地页（<768px 显示，桌面端隐藏） -->
    <section v-if="!isLoggedIn" class="mobile-landing">
      <div class="ml-brand">
        <img :src="logoImage" alt="Slink Logo" class="ml-brand-logo">
        <span>{{ siteName }}</span>
      </div>
      <div class="ml-hero">
        <h1 class="ml-title">你的照片，<br>安放在自己的云里</h1>
        <p class="ml-desc">{{ siteDescription || '私人照片库与图床，上传、整理、分享，都在你自己的服务器上。' }}</p>
        <p v-if="siteNotice" class="ml-notice"><i class="fa fa-bullhorn mr-1"></i>{{ siteNotice }}</p>
      </div>
      <div class="ml-wall" aria-hidden="true">
        <img class="ml-tile t-big" src="https://images.unsplash.com/photo-1501785888041-af3ef285b470?auto=format&fit=crop&w=900&h=600&q=70" alt="" loading="lazy">
        <img class="ml-tile" src="https://images.unsplash.com/photo-1470071459604-3b5ec3a7fe05?auto=format&fit=crop&w=600&h=800&q=70" alt="" loading="lazy">
        <img class="ml-tile" src="https://images.unsplash.com/photo-1441974231531-c6227db76b6e?auto=format&fit=crop&w=600&h=800&q=70" alt="" loading="lazy">
        <img class="ml-tile" src="https://images.unsplash.com/photo-1469474968028-56623f02e42e?auto=format&fit=crop&w=600&h=800&q=70" alt="" loading="lazy">
        <img class="ml-tile" src="https://images.unsplash.com/photo-1426604966848-d7adac402bff?auto=format&fit=crop&w=600&h=800&q=70" alt="" loading="lazy">
      </div>
      <div class="ml-actions">
        <button class="ml-btn-primary" @click="openModal">登录</button>
        <button v-if="isRegisterEnabled" class="ml-btn-secondary" @click="openModal(); activeTab = 'register'">注册账号</button>
      </div>
      <ul class="ml-features">
        <li><i class="fa fa-picture-o"></i><div><strong>照片时间线</strong><span>按拍摄时间整理，回忆那年今日</span></div></li>
        <li><i class="fa fa-cloud-upload"></i><div><strong>快速上传</strong><span>选图即传，一键复制分享链接</span></div></li>
        <li><i class="fa fa-lock"></i><div><strong>私有部署</strong><span>数据在你自己的服务器上</span></div></li>
      </ul>
      <p class="ml-foot">Copyright © 2018 - present Slink<span v-if="icpNo"> · {{ icpNo }}</span></p>
    </section>

    <!-- 主要内容区 -->
    <main class="home-main flex-grow container mx-auto px-4 py-6 pb-20">
      <div class="max-w-3xl mx-auto">
        <!-- 欢迎信息 -->
        <div class="home-hero text-center mb-6">
          <h1 class="text-[clamp(1.5rem,3vw,2rem)] font-bold text-neutral-800 mb-2">
            {{ siteName }}
          </h1>
          <p class="text-neutral-600 max-w-xl mx-auto text-sm">
            {{ siteDescription || '私有部署、登录后可上传与管理图片，支持拖拽与多种格式。' }}
          </p>
          <p v-if="siteNotice" class="mt-3 inline-block bg-amber-50 border border-amber-200 text-amber-700 text-xs rounded-lg px-3 py-2">
            <i class="fa fa-bullhorn mr-1"></i>{{ siteNotice }}
          </p>
        </div>
        
        <!-- 未登录提示 -->
        <div v-if="!isLoggedIn" class="guest-notice bg-primary/10 border border-primary/20 rounded-lg p-3 mb-6 text-center">
          <p class="text-neutral-700 text-sm">
            <i class="fa fa-info-circle mr-2 text-primary"></i>
            请登录后上传与管理图片
            <button @click="openModal" class="text-primary font-medium hover:underline">登录</button>
          </p>
        </div>
        
        <!-- 上传区域 -->
        <div class="upload-card bg-white rounded-xl shadow-sm p-4 md:p-6">
          <div 
            ref="uploadArea"
            class="upload-drop border-2 border-dashed border-neutral-300 rounded-lg p-6 md:p-8 text-center transition-all duration-300 hover:border-primary"
            :class="{ 'upload-area-active': isDragOver }"
            @dragenter.prevent="handleDragEnter"
            @dragover.prevent="handleDragOver"
            @dragleave.prevent="handleDragLeave"
            @drop.prevent="handleDrop"
          >
            <div class="mb-3 md:mb-4 text-4xl md:text-5xl text-neutral-300">
              <i class="fa fa-cloud-upload"></i>
            </div>
            <h3 class="text-lg md:text-xl font-medium mb-2">拖拽文件到此处上传</h3>
            <p class="text-neutral-500 mb-4 md:mb-6">或者</p>
            <button 
              @click="triggerFileInput"
              class="px-5 md:px-6 py-2 bg-primary text-white rounded-lg shadow-sm hover:bg-primary/90 transition-colors inline-flex items-center text-sm md:text-base"
            >
              <i class="fa fa-folder-open mr-2"></i> 选择文件
            </button>
            <input 
              ref="fileInput"
              type="file" 
              multiple 
              class="hidden" 
              @change="handleFileSelect"
              accept="image/*"
            />
            <p class="text-neutral-500 mt-4 text-xs">
              <i class="fa fa-info-circle mr-1"></i>
              登录后按系统上传策略上传与管理图片
              <span v-if="isSystemConfigLoaded && defaultStorageGB > 0">
                ，默认配额约 {{ defaultStorageGB }} GB（可在后台调整）
              </span>
            </p>
          </div>
          
          <!-- 上传须知 -->
          <div class="upload-notes mt-4 md:mt-6 bg-neutral-50 rounded-lg p-3 md:p-4">
            <h4 class="font-medium text-sm md:text-base mb-2 flex items-center">
              <i class="fa fa-exclamation-triangle mr-2 text-orange-500"></i>
              上传须知
            </h4>
            <ul class="space-y-1 text-neutral-600 text-xs">
              <li class="flex items-start">
                <i class="fa fa-check-circle text-green-500 mt-0.5 mr-2"></i>
                <span>支持 JPG、PNG、GIF、WebP 等常见图片格式（以系统上传策略为准）</span>
              </li>
              <li class="flex items-start">
                <i class="fa fa-clock-o text-orange-500 mt-0.5 mr-2"></i>
                <span>图片保存在你自己的服务器或对象存储中</span>
              </li>
              <li class="flex items-start">
                <i class="fa fa-ban text-red-500 mt-0.5 mr-2"></i>
                <span>请勿上传违反法律法规的内容，我们保留追究责任的权利</span>
              </li>
            </ul>
          </div>
        </div>
        
        <!-- 功能介绍 -->
        <div class="mt-8 grid grid-cols-1 md:grid-cols-3 gap-4">
          <div class="feature-card bg-white rounded-xl shadow-sm p-4 text-center card-hover">
            <div class="w-12 h-12 bg-primary/10 rounded-full flex items-center justify-center mx-auto mb-3">
              <i class="fa fa-rocket text-primary text-lg"></i>
            </div>
            <h3 class="font-medium text-base mb-2">高速上传</h3>
            <p class="text-neutral-600 text-xs">
              采用优化的上传协议，支持断点续传，确保大文件快速稳定上传
            </p>
          </div>
          
          <div class="feature-card bg-white rounded-xl shadow-sm p-4 text-center card-hover">
            <div class="w-12 h-12 bg-primary/10 rounded-full flex items-center justify-center mx-auto mb-3">
              <i class="fa fa-lock text-primary text-lg"></i>
            </div>
            <h3 class="font-medium text-base mb-2">安全可靠</h3>
            <p class="text-neutral-600 text-xs">
              所有图片加密存储，多重备份，确保您的图片安全不丢失
            </p>
          </div>
          
          <div class="feature-card bg-white rounded-xl shadow-sm p-4 text-center card-hover">
            <div class="w-12 h-12 bg-primary/10 rounded-full flex items-center justify-center mx-auto mb-3">
              <i class="fa fa-share-alt text-primary text-lg"></i>
            </div>
            <h3 class="font-medium text-base mb-2">便捷分享</h3>
            <p class="text-neutral-600 text-xs">
              一键复制多种格式链接，支持Markdown、HTML等，方便在各平台分享
            </p>
          </div>
        </div>

        <!-- 统计信息 -->
        <div class="tips-card mt-8 bg-white rounded-xl shadow-sm p-4">
          <h3 class="text-base font-medium mb-4 text-center flex items-center justify-center">
            <i class="fa fa-bar-chart mr-2 text-primary"></i>
            使用提示
          </h3>
          <div class="grid grid-cols-1 md:grid-cols-3 gap-3 text-sm text-neutral-600 text-center">
            <div>数据保存在您自己的服务器或对象存储</div>
            <div>支持多用户与权限管理</div>
            <div>存储路径、外链格式可在后台配置</div>
          </div>
        </div>
      </div>
    </main>

    <!-- 页脚 -->
    <footer class="home-footer bg-white border-t border-neutral-200 py-4 fixed bottom-0 left-0 right-0 z-30">
      <div class="container mx-auto px-4">
        <div class="flex flex-col md:flex-row justify-between items-center">
          <div class="mb-3 md:mb-0">
            <p class="text-neutral-500 text-xs flex items-center">
              <i class="fa fa-copyright mr-1"></i>
              Copyright © 2018 - present Slink. All rights reserved.
            </p>
            <p class="text-neutral-500 text-xs mt-1 flex items-center">
              <i class="fa fa-exclamation-triangle mr-1"></i>
              请勿上传违反中国大陆和香港法律的图片，违者后果自负。
            </p>
            <p v-if="icpNo" class="text-neutral-500 text-xs mt-1">{{ icpNo }}</p>
          </div>
          
        </div>
      </div>
    </footer>

    <!-- 登录/注册模态框 -->
    <div 
      v-show="showModal" 
      class="modal-backdrop"
      @click="closeModal"
    >
      <div 
        class="bg-white rounded-xl shadow-xl w-full max-w-md p-6 relative transform transition-all"
        @click.stop
      >
        <button 
          @click="closeModal"
          class="absolute top-4 right-4 text-neutral-400 hover:text-neutral-600"
        >
          <i class="fa fa-times text-xl"></i>
        </button>
        
        <!-- 登录/注册切换 -->
        <div class="flex mb-4 border-b border-neutral-200">
          <button
            :class="['flex-1 py-2 text-sm font-medium text-center transition-colors', activeTab === 'login' ? 'text-primary border-b-2 border-primary' : 'text-neutral-500 hover:text-neutral-700']"
            @click="activeTab = 'login'"
          ><i class="fa fa-sign-in mr-1"></i> 登录</button>
          <button
            v-if="isRegisterEnabled"
            :class="['flex-1 py-2 text-sm font-medium text-center transition-colors', activeTab === 'register' ? 'text-primary border-b-2 border-primary' : 'text-neutral-500 hover:text-neutral-700']"
            @click="activeTab = 'register'"
          ><i class="fa fa-user-plus mr-1"></i> 注册</button>
        </div>

        <!-- 错误提示 -->
        <div v-if="loginError" class="mb-4 p-3 bg-red-50 border border-red-200 rounded-lg">
          <p class="text-red-600 text-sm flex items-center">
            <i class="fa fa-exclamation-circle mr-2"></i>
            {{ loginError }}
          </p>
        </div>

        <!-- 登录表单 -->
        <div v-show="activeTab === 'login'">
          <div class="mb-4">
            <label class="block text-neutral-700 mb-2 flex items-center">
              <i class="fa fa-user mr-2"></i>登录账号
            </label>
            <input
              v-model="loginForm.username"
              type="text"
              class="form-input"
              placeholder="请输入登录账号"
              autocomplete="username"
              :disabled="isSubmitting"
              @keyup.enter="handleLogin"
            >
          </div>
          <div class="mb-4">
            <label class="block text-neutral-700 mb-2 flex items-center">
              <i class="fa fa-lock mr-2"></i>密码
            </label>
            <input
              v-model="loginForm.password"
              type="password"
              class="form-input"
              placeholder="请输入密码"
              :disabled="isSubmitting"
              @keyup.enter="handleLogin"
            >
          </div>
          <button
            @click="handleLogin"
            :disabled="isSubmitting"
            class="w-full py-3 bg-primary text-white rounded-lg hover:bg-primary/90 transition-colors font-medium flex items-center justify-center disabled:opacity-50 disabled:cursor-not-allowed"
          >
            <i v-if="isSubmitting" class="fa fa-spinner fa-spin mr-2"></i>
            <i v-else class="fa fa-sign-in mr-2"></i>
            {{ isSubmitting ? '登录中...' : '登录' }}
          </button>
        </div>

        <!-- 注册表单 -->
        <div v-show="activeTab === 'register'">
          <div class="mb-4">
            <label class="block text-neutral-700 mb-2 flex items-center">
              <i class="fa fa-user mr-2"></i>登录账号
            </label>
            <input
              v-model="registerForm.username"
              type="text"
              class="form-input"
              placeholder="设置登录账号"
              autocomplete="username"
              :disabled="isSubmitting"
              @keyup.enter="handleRegister"
            >
          </div>
          <div class="mb-4">
            <label class="block text-neutral-700 mb-2 flex items-center">
              <i class="fa fa-id-card mr-2"></i>昵称
            </label>
            <input
              v-model="registerForm.name"
              type="text"
              class="form-input"
              placeholder="给自己起个名字（可选）"
              :disabled="isSubmitting"
              @keyup.enter="handleRegister"
            >
          </div>
          <div class="mb-4">
            <label class="block text-neutral-700 mb-2 flex items-center">
              <i class="fa fa-lock mr-2"></i>密码
            </label>
            <input
              v-model="registerForm.password"
              type="password"
              class="form-input"
              placeholder="至少6位密码"
              :disabled="isSubmitting"
              @keyup.enter="handleRegister"
            >
          </div>
          <button
            @click="handleRegister"
            :disabled="isSubmitting"
            class="w-full py-3 bg-green-600 text-white rounded-lg hover:bg-green-700 transition-colors font-medium flex items-center justify-center disabled:opacity-50 disabled:cursor-not-allowed"
          >
            <i v-if="isSubmitting" class="fa fa-spinner fa-spin mr-2"></i>
            <i v-else class="fa fa-user-plus mr-2"></i>
            {{ isSubmitting ? '注册中...' : '注册' }}
          </button>
        </div>

        <p class="mt-4 text-center text-xs text-neutral-500" v-if="activeTab === 'login'">
          <span v-if="isRegisterEnabled">没有账号？<a href="#" @click.prevent="activeTab = 'register'" class="text-primary hover:underline">立即注册</a></span>
          <span v-else>暂不提供公开注册</span>
        </p>
        <p class="mt-4 text-center text-xs text-neutral-500" v-if="activeTab === 'register'">
          已有账号？<a href="#" @click.prevent="activeTab = 'login'" class="text-primary hover:underline">去登录</a>
        </p>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted, computed } from 'vue'
import { useRouter } from 'vue-router'
import { useUserStore } from '../stores/user'
import { usePendingUploadStore } from '../stores/pending-upload'
import logoImage from '../assets/logo.png'
import { http } from '../utils/request'

const router = useRouter()
const userStore = useUserStore()
const pendingUpload = usePendingUploadStore()

// 响应式数据
const showModal = ref(false)
const isDragOver = ref(false)
const uploadArea = ref<HTMLElement>()
const fileInput = ref<HTMLInputElement>()

// 表单数据
const activeTab = ref<'login' | 'register'>('login')
const loginForm = reactive({
  username: '',
  password: '',
})
const registerForm = reactive({
  username: '',
  name: '',
  password: ''
})

// 表单验证状态
const loginError = ref('')
const isSubmitting = ref(false)

// 是否开启注册
const isRegisterEnabled = computed(() => userStore.isRegisterEnabled)

// 计算属性
const isLoggedIn = computed(() => userStore.isLoggedIn)
const userName = computed(() => userStore.userName)

const siteName = computed(() => userStore.siteName)
const siteNotice = computed(() => userStore.siteNotice)
const siteDescription = computed(() => userStore.siteDescription)
const icpNo = computed(() => userStore.icpNo)
const defaultStorageGB = computed(() => userStore.defaultStorageGB)
const isSystemConfigLoaded = computed(() => userStore.isSystemConfigLoaded)

// 模态框控制
const openModal = () => {
  if (isLoggedIn.value) {
    router.push('/admin')
    return
  }
  showModal.value = true
  document.body.style.overflow = 'hidden'
}

const closeModal = () => {
  showModal.value = false
  document.body.style.overflow = ''
  loginError.value = ''
  loginForm.username = ''
  loginForm.password = ''
  registerForm.username = ''
  registerForm.name = ''
  registerForm.password = ''
  activeTab.value = 'login'
}

// 文件上传相关
const triggerFileInput = () => {
  if (!isLoggedIn.value) {
    openModal()
    return
  }
  fileInput.value?.click()
}

const handleFileSelect = (event: Event) => {
  const target = event.target as HTMLInputElement
  if (target.files && target.files.length > 0) {
    if (!isLoggedIn.value) {
      openModal()
      target.value = ''
      return
    }
    pendingUpload.setFiles(target.files)
    target.value = ''
    router.push('/admin')
  }
}

// 拖拽事件处理
const handleDragEnter = (e: DragEvent) => {
  e.preventDefault()
  isDragOver.value = true
}

const handleDragOver = (e: DragEvent) => {
  e.preventDefault()
  isDragOver.value = true
}

const handleDragLeave = (e: DragEvent) => {
  e.preventDefault()
  isDragOver.value = false
}

const handleDrop = (e: DragEvent) => {
  e.preventDefault()
  isDragOver.value = false
  
  const files = e.dataTransfer?.files
  if (files && files.length > 0) {
    if (!isLoggedIn.value) {
      openModal()
      return
    }
    pendingUpload.setFiles(files)
    router.push('/admin')
  }
}

// 表单处理
const handleLogin = async () => {
  // 表单验证
  if (!loginForm.username.trim()) {
    loginError.value = '请输入登录账号'
    return
  }
  
  if (!loginForm.password.trim()) {
    loginError.value = '请输入密码'
    return
  }

  isSubmitting.value = true
  loginError.value = ''

  try {
    const response = await userStore.login(loginForm.username.trim(), loginForm.password)
    
    if (response.status) {
      closeModal()
      router.push('/admin')
    } else {
      loginError.value = response.message || '登录失败'
    }
  } catch (error: any) {
    if (error.response?.data?.message) {
      loginError.value = error.response?.data?.message || error.response?.data?.error || '登录失败'
    } else if (error.response?.status === 401) {
      loginError.value = '账号或密码错误'
    } else if (error.response?.status === 0 || error.code === 'NETWORK_ERROR') {
      loginError.value = '网络连接失败，请检查网络设置'
    } else {
      loginError.value = '登录失败，请稍后重试'
    }
  } finally {
    isSubmitting.value = false
  }
}

// 注册处理
const handleRegister = async () => {
  if (!registerForm.username.trim()) {
    loginError.value = '请输入登录账号'
    return
  }
  if (!registerForm.password.trim() || registerForm.password.length < 6) {
    loginError.value = '密码至少6位'
    return
  }

  isSubmitting.value = true
  loginError.value = ''

  try {
    const res = await http.post('/api/register', {
      username: registerForm.username.trim(),
      name: registerForm.name.trim() || registerForm.username.trim(),
      password: registerForm.password
    })
    if (res.data.status) {
      // 注册成功，自动登录
      const data = res.data.data
      userStore.setLoginData(data.token, data.user_id, data.account, data.name)
      closeModal()
      router.push('/admin')
    } else {
      loginError.value = res.data.message || '注册失败'
    }
  } catch (error: any) {
    loginError.value = error.response?.data?.message || '注册失败，请稍后重试'
  } finally {
    isSubmitting.value = false
  }
}

// 登出
const handleLogout = () => {
  userStore.logout()
  router.push('/')
}

// 生命周期
onMounted(async () => {
  // Font Awesome 已在 main.ts 本地打包引入
  
  // 检查初始化状态
  try {
    const response = await http.get('/api/init/status')
    if (response.data.code === 200 && !response.data.data.is_initialized) {
      // 系统未初始化，跳转到初始化页面
      router.push('/init')
      return
    }
  } catch (error) {
  }
  
  // 获取系统配置
  try {
    await userStore.getSystemInfo()
  } catch (error) {
  }
  
})
</script>

<style scoped>
/* 卡片悬停效果 */
.card-hover {
  transition: all 0.3s ease;
}

.card-hover:hover {
  transform: translateY(-4px);
  box-shadow: 0 10px 25px rgba(0, 0, 0, 0.1);
}

/* 上传区域激活状态 */
.upload-area-active {
  border-color: #3b82f6;
  background-color: #eff6ff;
}

/* 模态框背景 */
.modal-backdrop {
  position: fixed;
  top: 0;
  left: 0;
  width: 100%;
  height: 100%;
  background-color: rgba(0, 0, 0, 0.5);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 50;
  backdrop-filter: blur(4px);
}

/* 表单输入框样式 */
.form-input {
  width: 100%;
  padding: 0.75rem;
  border: 1px solid #d1d5db;
  border-radius: 0.5rem;
  font-size: 0.875rem;
  transition: all 0.2s ease;
}

.form-input:focus {
  outline: none;
  border-color: #3b82f6;
  box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
}

/* 按钮悬停效果增强 */
button:hover {
  transform: translateY(-1px);
}

/* 统计卡片动画 */
@keyframes countUp {
  from {
    opacity: 0;
    transform: translateY(20px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

/* 图标动画 */
.fa {
  transition: transform 0.2s ease;
}

button:hover .fa,
a:hover .fa {
  transform: scale(1.1);
}


/* ===== 未登录首页质感层（仅 .guest-home，已登录不受影响） ===== */
.guest-home {
  background:
    radial-gradient(56rem 30rem at 12% -6%, rgba(147, 197, 253, .20), transparent 62%),
    radial-gradient(48rem 28rem at 92% 4%, rgba(253, 224, 196, .26), transparent 60%),
    radial-gradient(52rem 34rem at 55% 108%, rgba(187, 230, 205, .18), transparent 62%),
    #f7f8fa;
  color: #1d2733;
}
.guest-home .home-header {
  background: rgba(255, 255, 255, .78);
  backdrop-filter: saturate(1.5) blur(14px);
  -webkit-backdrop-filter: saturate(1.5) blur(14px);
  box-shadow: none;
  border-bottom: 1px solid rgba(29, 39, 51, .06);
}
.guest-home .home-header img { border-radius: .45rem; }
.guest-home .home-main { padding-top: 3.25rem; }
.guest-home .home-hero h1 {
  font-size: clamp(2rem, 4.2vw, 2.75rem);
  font-weight: 750; letter-spacing: .01em; color: #18222e; margin-bottom: .65rem;
}
.guest-home .home-hero p { font-size: .95rem; line-height: 1.75; color: #68707c; }
.guest-home .guest-notice {
  background: rgba(255, 255, 255, .72); border: 1px solid rgba(22, 93, 255, .14);
  border-radius: 999px; padding: .55rem 1.1rem; width: fit-content; margin-left: auto; margin-right: auto;
  box-shadow: 0 6px 18px rgba(29, 39, 51, .05);
}
.guest-home .upload-card,
.guest-home .feature-card,
.guest-home .tips-card {
  border: 1px solid rgba(29, 39, 51, .055);
  border-radius: 1.35rem;
  box-shadow: 0 14px 36px rgba(29, 39, 51, .06), 0 2px 8px rgba(29, 39, 51, .04);
}
.guest-home .upload-card { padding: 1.6rem; }
.guest-home .upload-drop {
  border: 1.5px dashed rgba(22, 93, 255, .28);
  border-radius: 1.05rem;
  background: linear-gradient(180deg, rgba(238, 245, 255, .65), rgba(255, 255, 255, .35));
  padding-top: 2.6rem; padding-bottom: 2.6rem;
}
.guest-home .upload-drop:hover { border-color: rgba(22, 93, 255, .55); background: linear-gradient(180deg, rgba(232, 242, 255, .9), rgba(255,255,255,.45)); }
.guest-home .upload-drop h3 { font-weight: 650; color: #22303f; letter-spacing: .01em; }
.guest-home .upload-notes { background: #f7f8fa; border-radius: .9rem; }
.guest-home .feature-card { padding: 1.5rem 1.25rem; }
.guest-home .feature-card h3 { font-weight: 650; color: #22303f; }
.guest-home .feature-card p { line-height: 1.7; }
.guest-home .home-footer {
  background: rgba(255, 255, 255, .78);
  backdrop-filter: saturate(1.5) blur(14px);
  -webkit-backdrop-filter: saturate(1.5) blur(14px);
  border-top: 1px solid rgba(29, 39, 51, .06);
}

/* ===== 移动端未登录落地页 ===== */
.mobile-landing { display: none; }
@media (max-width: 767px) {
  .guest-home .home-header,
  .guest-home .home-main,
  .guest-home .home-footer { display: none; }
  .guest-home .mobile-landing {
    display: flex; flex-direction: column; flex: 1;
    padding: calc(env(safe-area-inset-top, 0px) + 1.4rem) 1.35rem calc(env(safe-area-inset-bottom, 0px) + 1.1rem);
    max-width: 28rem; width: 100%; margin: 0 auto; box-sizing: border-box;
  }
  .ml-brand { display: flex; align-items: center; gap: .55rem; font-weight: 700; font-size: 1rem; color: #22303f; }
  .ml-brand-logo { height: 1.9rem; width: 1.9rem; border-radius: .55rem; object-fit: cover; box-shadow: 0 4px 12px rgba(29,39,51,.10); }
  .ml-hero { margin-top: 1.8rem; }
  .ml-title { font-size: 2.05rem; line-height: 1.28; font-weight: 780; letter-spacing: .01em; color: #16202c; margin: 0; }
  .ml-desc { margin: .85rem 0 0; font-size: .95rem; line-height: 1.75; color: #68707c; max-width: 19rem; }
  .ml-notice { margin-top: 1rem; display: inline-block; background: rgba(255,251,235,.9); border: 1px solid #f3dfae; color: #92600a; font-size: .8125rem; border-radius: 999px; padding: .45rem .85rem; }

  /* 照片墙：纯 CSS 柔和风景占位，无外链图 */
  .ml-wall {
    margin-top: 1.9rem; display: grid; gap: .55rem;
    grid-template-columns: 1.25fr 1fr 1fr;
    grid-template-rows: 5.1rem 5.1rem;
  }
  .ml-tile { width: 100%; height: 100%; object-fit: cover; border-radius: 1rem; box-shadow: 0 8px 20px rgba(29,39,51,.12); }
  .t-big { grid-row: span 2; }
  .t-sea   { grid-row: span 2; background:
    radial-gradient(1.5rem 1.5rem at 72% 22%, rgba(255,246,220,.95), rgba(255,246,220,0) 70%),
    linear-gradient(180deg, #bcd9ef 0%, #e3f0f8 40%, #a9cadd 46%, #7fb0cb 100%); }
  .t-dusk  { background:
    radial-gradient(1.15rem 1.15rem at 30% 62%, rgba(255,236,205,.95), rgba(255,236,205,0) 72%),
    linear-gradient(180deg, #d9d7ec 0%, #f2ddcf 58%, #c9b3c4 100%); }
  .t-hill  { background:
    radial-gradient(6rem 3.4rem at 15% 115%, #7fae8d 62%, transparent 63%),
    radial-gradient(6rem 3.8rem at 95% 120%, #5f9377 62%, transparent 63%),
    linear-gradient(180deg, #dcedf2, #eef4ec); }
  .t-mist  { background:
    linear-gradient(180deg, rgba(255,255,255,0) 55%, rgba(255,255,255,.55) 78%, rgba(255,255,255,0) 100%),
    linear-gradient(165deg, #a9c4d6, #d7e5ec 70%); }
  .t-field { background:
    radial-gradient(1rem 1rem at 78% 26%, rgba(255,250,224,.95), rgba(255,250,224,0) 72%),
    linear-gradient(180deg, #cfe4ef 0 42%, #bcd2ae 50%, #8fb483 100%); }
  .t-night { background:
    radial-gradient(.32rem .32rem at 26% 30%, rgba(255,255,255,.9), transparent 70%),
    radial-gradient(.24rem .24rem at 62% 18%, rgba(255,255,255,.8), transparent 70%),
    radial-gradient(.28rem .28rem at 82% 44%, rgba(255,255,255,.75), transparent 70%),
    linear-gradient(180deg, #46586e, #71859c); }

  .ml-actions { margin-top: 1.9rem; display: flex; flex-direction: column; gap: .7rem; }
  .ml-btn-primary, .ml-btn-secondary {
    width: 100%; min-height: 3.3rem; border-radius: 1rem; font-size: 1.05rem; font-weight: 650; cursor: pointer;
    transition: transform .15s ease, background .15s ease;
  }
  .ml-btn-primary { background: #165dff; color: #fff; border: none; box-shadow: 0 12px 26px rgba(22,93,255,.28); }
  .ml-btn-primary:active { background: #0f4ed6; transform: scale(.99); }
  .ml-btn-secondary { background: rgba(255,255,255,.85); color: #22303f; border: 1px solid rgba(29,39,51,.09); }
  .ml-btn-secondary:active { transform: scale(.99); }

  .ml-features {
    margin: 1.6rem 0 0; padding: .35rem 1.05rem; list-style: none;
    background: rgba(255,255,255,.82); border: 1px solid rgba(29,39,51,.055);
    border-radius: 1.25rem; box-shadow: 0 12px 30px rgba(29,39,51,.05);
  }
  .ml-features li { display: flex; align-items: center; gap: .95rem; padding: .85rem 0; }
  .ml-features li + li { border-top: 1px solid rgba(29,39,51,.055); }
  .ml-features i {
    width: 2.55rem; height: 2.55rem; flex: none; border-radius: .8rem;
    background: rgba(22,93,255,.08); color: #165dff;
    display: flex; align-items: center; justify-content: center; font-size: 1.05rem;
  }
  .ml-features strong { display: block; font-size: .94rem; font-weight: 650; color: #22303f; }
  .ml-features span { display: block; font-size: .81rem; color: #7a828e; margin-top: .15rem; }
  .ml-foot { margin-top: auto; padding-top: 1.8rem; text-align: center; font-size: .72rem; color: #a7adb6; }
}

/* 响应式优化 */
@media (max-width: 768px) {
  .modal-backdrop > div {
    margin: 1rem;
    max-height: calc(100vh - 2rem);
    overflow-y: auto;
  }
}

/* 加载动画 */
@keyframes pulse {
  0%, 100% {
    opacity: 1;
  }
  50% {
    opacity: 0.5;
  }
}

.loading {
  animation: pulse 2s cubic-bezier(0.4, 0, 0.6, 1) infinite;
}

/* 成功状态 */
.success {
  color: #10b981;
}

/* 警告状态 */
.warning {
  color: #f59e0b;
}

/* 错误状态 */
.error {
  color: #ef4444;
}

/* 信息状态 */
.info {
  color: #3b82f6;
}

/* 表单输入框焦点效果 */
.form-input:focus {
  outline: none;
  border-color: #3b82f6;
  box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
  transform: translateY(-1px);
}

/* 按钮禁用状态 */
button:disabled {
  opacity: 0.6;
  cursor: not-allowed;
  transform: none !important;
}

/* 成功提示动画 */
@keyframes slideIn {
  from {
    opacity: 0;
    transform: translateY(-10px);
  }
  to {
    opacity: 1;
    transform: translateY(0);
  }
}

.bg-green-50 {
  animation: slideIn 0.3s ease-out;
}

/* 错误提示动画 */
@keyframes shake {
  0%, 100% {
    transform: translateX(0);
  }
  25% {
    transform: translateX(-5px);
  }
  75% {
    transform: translateX(5px);
  }
}

.bg-red-50 {
  animation: shake 0.5s ease-in-out;
}
</style> 
