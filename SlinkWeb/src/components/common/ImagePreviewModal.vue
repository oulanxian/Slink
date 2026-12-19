<template>
  <Teleport to="body">
    <div class="preview-overlay" @click.self="close" @keydown.esc="close">
      <!-- 顶部工具栏 -->
      <div class="preview-toolbar">
        <span class="preview-name" :title="name">{{ name }}</span>
        <button class="preview-close" @click="close" title="关闭 (Esc)">
          <i class="fa fa-times"></i>
        </button>
      </div>

      <!-- 图片主体：左右滑动 / 方向键切换（传 hasPrev/hasNext 时启用） -->
      <div
        class="preview-body"
        @click.self="close"
        @touchstart.passive="onTouchStart"
        @touchend.passive="onTouchEnd"
      >
        <button
          v-if="hasPrev"
          class="preview-nav preview-nav-prev"
          title="上一张 (←)"
          @click.stop="emit('prev')"
        >
          <i class="fa fa-chevron-left"></i>
        </button>
        <img
          v-if="url"
          :src="url"
          :alt="name"
          class="preview-image"
          draggable="false"
          @click.stop
        >
        <div v-else class="preview-empty">图片地址不可用</div>
        <button
          v-if="hasNext"
          class="preview-nav preview-nav-next"
          title="下一张 (→)"
          @click.stop="emit('next')"
        >
          <i class="fa fa-chevron-right"></i>
        </button>
      </div>
    </div>
  </Teleport>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue'

const props = withDefaults(
  defineProps<{
    url: string
    name: string
    hasPrev?: boolean
    hasNext?: boolean
  }>(),
  { hasPrev: false, hasNext: false }
)

const emit = defineEmits<{
  close: []
  prev: []
  next: []
}>()

const close = () => emit('close')

const onKeydown = (e: KeyboardEvent) => {
  if (e.key === 'Escape') close()
  else if (e.key === 'ArrowLeft' && props.hasPrev) emit('prev')
  else if (e.key === 'ArrowRight' && props.hasNext) emit('next')
}

// 触摸左右滑动切换：横向位移明显大于纵向才算滑动，避免误触
let touchStartX = 0
let touchStartY = 0
const onTouchStart = (e: TouchEvent) => {
  touchStartX = e.changedTouches[0]?.clientX ?? 0
  touchStartY = e.changedTouches[0]?.clientY ?? 0
}
const onTouchEnd = (e: TouchEvent) => {
  const dx = (e.changedTouches[0]?.clientX ?? 0) - touchStartX
  const dy = (e.changedTouches[0]?.clientY ?? 0) - touchStartY
  if (Math.abs(dx) < 48 || Math.abs(dx) < Math.abs(dy) * 1.5) return
  if (dx < 0 && props.hasNext) emit('next')
  else if (dx > 0 && props.hasPrev) emit('prev')
}

onMounted(() => {
  document.addEventListener('keydown', onKeydown)
  document.body.style.overflow = 'hidden'
})

onUnmounted(() => {
  document.removeEventListener('keydown', onKeydown)
  document.body.style.overflow = ''
})
</script>

<style scoped>
.preview-overlay {
  position: fixed;
  inset: 0;
  background-color: rgba(0, 0, 0, 0.85);
  z-index: 2000;
  display: flex;
  flex-direction: column;
}

.preview-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 20px;
  color: #fff;
  flex-shrink: 0;
}

.preview-name {
  font-size: 14px;
  color: #e5e7eb;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 80vw;
}

.preview-close {
  width: 40px;
  height: 40px;
  border-radius: 50%;
  border: none;
  background-color: rgba(255, 255, 255, 0.15);
  color: #fff;
  font-size: 18px;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: background-color 0.2s;
  flex-shrink: 0;
}

.preview-close:hover {
  background-color: rgba(255, 255, 255, 0.3);
}

.preview-body {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: auto;
  padding: 0 24px 24px;
  cursor: zoom-out;
}

.preview-image {
  max-width: 92vw;
  max-height: calc(100vh - 120px);
  object-fit: contain;
  border-radius: 4px;
  box-shadow: 0 8px 32px rgba(0, 0, 0, 0.5);
  cursor: default;
  background-color: #fff;
}

.preview-empty {
  color: #9ca3af;
  font-size: 14px;
}

.preview-nav {
  position: absolute;
  top: 50%;
  transform: translateY(-50%);
  width: 44px;
  height: 44px;
  border-radius: 50%;
  border: none;
  background-color: rgba(255, 255, 255, 0.15);
  color: #fff;
  font-size: 16px;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: background-color 0.2s;
  z-index: 1;
}

.preview-nav:hover {
  background-color: rgba(255, 255, 255, 0.3);
}

.preview-nav-prev {
  left: 16px;
}

.preview-nav-next {
  right: 16px;
}

.preview-body {
  position: relative;
}
</style>
