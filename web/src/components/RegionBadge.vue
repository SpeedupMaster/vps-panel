<script setup>
import { computed } from 'vue'

const props = defineProps({
  code: { type: String, default: '' },
  size: { type: String, default: 'sm' }, // 'sm' | 'md'
})

const cc = computed(() => {
  const raw = (props.code || '').trim().toUpperCase()
  return raw === 'UK' ? 'GB' : raw
})

const KNOWN = new Set([
  'US', 'DE', 'HK', 'JP', 'SG', 'GB', 'KR', 'TW', 'NL', 'FR',
  'CA', 'RU', 'CH', 'SE', 'FI', 'PL', 'IT', 'LU', 'AU', 'IE', 'AT', 'BE', 'VN', 'UA',
])
const hasSvg = computed(() => KNOWN.has(cc.value))
</script>

<template>
  <span :class="['rbadge', size]" :title="cc || '未知地区'" aria-hidden="true">
    <svg v-if="hasSvg" viewBox="0 0 24 16" class="rflag">
      <!-- US -->
      <template v-if="cc === 'US'">
        <rect width="24" height="16" fill="#fff" />
        <rect y="0" width="24" height="1.8" fill="#c93640" />
        <rect y="3.5" width="24" height="1.8" fill="#c93640" />
        <rect y="7.1" width="24" height="1.8" fill="#c93640" />
        <rect y="10.6" width="24" height="1.8" fill="#c93640" />
        <rect y="14.2" width="24" height="1.8" fill="#c93640" />
        <rect width="10.5" height="8.9" fill="#2c4b8f" />
        <circle cx="2.5" cy="2.3" r="0.7" fill="#fff" /><circle cx="5.2" cy="2.3" r="0.7" fill="#fff" /><circle cx="8" cy="2.3" r="0.7" fill="#fff" />
        <circle cx="3.8" cy="4.4" r="0.7" fill="#fff" /><circle cx="6.6" cy="4.4" r="0.7" fill="#fff" />
        <circle cx="2.5" cy="6.6" r="0.7" fill="#fff" /><circle cx="5.2" cy="6.6" r="0.7" fill="#fff" /><circle cx="8" cy="6.6" r="0.7" fill="#fff" />
      </template>
      <!-- DE -->
      <template v-else-if="cc === 'DE'">
        <rect width="24" height="5.34" fill="#1e1e1e" />
        <rect y="5.33" width="24" height="5.34" fill="#d02f36" />
        <rect y="10.66" width="24" height="5.34" fill="#f2c438" />
      </template>
      <!-- HK -->
      <template v-else-if="cc === 'HK'">
        <rect width="24" height="16" fill="#d62828" />
        <circle cx="12" cy="8" r="1.4" fill="#fff" />
        <circle cx="12" cy="4.6" r="1.5" fill="#fff" />
        <circle cx="15.2" cy="6.9" r="1.5" fill="#fff" />
        <circle cx="14" cy="10.7" r="1.5" fill="#fff" />
        <circle cx="10" cy="10.7" r="1.5" fill="#fff" />
        <circle cx="8.8" cy="6.9" r="1.5" fill="#fff" />
      </template>
      <!-- JP -->
      <template v-else-if="cc === 'JP'">
        <rect width="24" height="16" fill="#fff" />
        <circle cx="12" cy="8" r="4.4" fill="#ce2939" />
      </template>
      <!-- SG -->
      <template v-else-if="cc === 'SG'">
        <rect width="24" height="8" fill="#d82e3b" />
        <rect y="8" width="24" height="8" fill="#fff" />
        <circle cx="6.4" cy="4" r="2.6" fill="#fff" />
        <circle cx="7.4" cy="4" r="2.2" fill="#d82e3b" />
        <circle cx="9.6" cy="3.1" r="0.6" fill="#fff" />
        <circle cx="10.8" cy="4.2" r="0.6" fill="#fff" />
        <circle cx="9.4" cy="5.1" r="0.6" fill="#fff" />
      </template>
      <!-- GB -->
      <template v-else-if="cc === 'GB'">
        <rect width="24" height="16" fill="#1e3c78" />
        <path d="M0 0L24 16M24 0L0 16" stroke="#fff" stroke-width="3" />
        <path d="M0 0L24 16M24 0L0 16" stroke="#cf2734" stroke-width="1.4" />
        <path d="M12 0V16M0 8H24" stroke="#fff" stroke-width="4.4" />
        <path d="M12 0V16M0 8H24" stroke="#cf2734" stroke-width="2.4" />
      </template>
      <!-- KR -->
      <template v-else-if="cc === 'KR'">
        <rect width="24" height="16" fill="#fff" />
        <path d="M12 4.2A3.8 3.8 0 0 1 12 11.8A1.9 1.9 0 0 1 12 8A1.9 1.9 0 0 0 12 4.2Z" fill="#cd2e3a" />
        <path d="M12 11.8A3.8 3.8 0 0 1 12 4.2A1.9 1.9 0 0 1 12 8A1.9 1.9 0 0 0 12 11.8Z" fill="#1e499b" />
        <path d="M4 3.5L6.5 5.2M17.5 5.2L20 3.5M4 12.5L6.5 10.8M17.5 10.8L20 12.5" stroke="#222" stroke-width="1.2" />
      </template>
      <!-- TW -->
      <template v-else-if="cc === 'TW'">
        <rect width="24" height="16" fill="#d62828" />
        <rect width="12" height="8" fill="#1b3a7a" />
        <circle cx="6" cy="4" r="2.2" fill="#fff" />
      </template>
      <!-- NL -->
      <template v-else-if="cc === 'NL'">
        <rect width="24" height="5.34" fill="#ae1c28" />
        <rect y="5.33" width="24" height="5.34" fill="#fff" />
        <rect y="10.66" width="24" height="5.34" fill="#21468b" />
      </template>
      <!-- LU -->
      <template v-else-if="cc === 'LU'">
        <rect width="24" height="5.34" fill="#d92b3a" />
        <rect y="5.33" width="24" height="5.34" fill="#fff" />
        <rect y="10.66" width="24" height="5.34" fill="#46a8e0" />
      </template>
      <!-- FR -->
      <template v-else-if="cc === 'FR'">
        <rect width="8" height="16" fill="#1c3f94" />
        <rect x="8" width="8" height="16" fill="#fff" />
        <rect x="16" width="8" height="16" fill="#d72638" />
      </template>
      <!-- IT -->
      <template v-else-if="cc === 'IT'">
        <rect width="8" height="16" fill="#1b874b" />
        <rect x="8" width="8" height="16" fill="#fff" />
        <rect x="16" width="8" height="16" fill="#cf2b36" />
      </template>
      <!-- IE -->
      <template v-else-if="cc === 'IE'">
        <rect width="8" height="16" fill="#169b62" />
        <rect x="8" width="8" height="16" fill="#fff" />
        <rect x="16" width="8" height="16" fill="#ff883e" />
      </template>
      <!-- BE -->
      <template v-else-if="cc === 'BE'">
        <rect width="8" height="16" fill="#1e1e1e" />
        <rect x="8" width="8" height="16" fill="#f3d03e" />
        <rect x="16" width="8" height="16" fill="#d72638" />
      </template>
      <!-- CA -->
      <template v-else-if="cc === 'CA'">
        <rect width="6" height="16" fill="#d62828" />
        <rect x="6" width="12" height="16" fill="#fff" />
        <rect x="18" width="6" height="16" fill="#d62828" />
        <path d="M12 3.5L13.4 6.8L15.4 6.2L14.2 9.2L15.2 10.2H12.7V12.5H11.3V10.2H8.8L9.8 9.2L8.6 6.2L10.6 6.8Z" fill="#d62828" />
      </template>
      <!-- RU -->
      <template v-else-if="cc === 'RU'">
        <rect width="24" height="5.34" fill="#fff" />
        <rect y="5.33" width="24" height="5.34" fill="#1d4aa8" />
        <rect y="10.66" width="24" height="5.34" fill="#d52b1e" />
      </template>
      <!-- CH -->
      <template v-else-if="cc === 'CH'">
        <rect width="24" height="16" fill="#d52b1e" />
        <rect x="10.4" y="3.5" width="3.2" height="9" fill="#fff" />
        <rect x="7.5" y="6.4" width="9" height="3.2" fill="#fff" />
      </template>
      <!-- SE -->
      <template v-else-if="cc === 'SE'">
        <rect width="24" height="16" fill="#1b63a8" />
        <rect x="7" width="3" height="16" fill="#f5ca2f" />
        <rect y="6.5" width="24" height="3" fill="#f5ca2f" />
      </template>
      <!-- FI -->
      <template v-else-if="cc === 'FI'">
        <rect width="24" height="16" fill="#fff" />
        <rect x="7" width="3.2" height="16" fill="#184a90" />
        <rect y="6.4" width="24" height="3.2" fill="#184a90" />
      </template>
      <!-- PL -->
      <template v-else-if="cc === 'PL'">
        <rect width="24" height="8" fill="#fff" />
        <rect y="8" width="24" height="8" fill="#dc143c" />
      </template>
      <!-- AT -->
      <template v-else-if="cc === 'AT'">
        <rect width="24" height="5.34" fill="#d62828" />
        <rect y="5.33" width="24" height="5.34" fill="#fff" />
        <rect y="10.66" width="24" height="5.34" fill="#d62828" />
      </template>
      <!-- AU -->
      <template v-else-if="cc === 'AU'">
        <rect width="24" height="16" fill="#123075" />
        <path d="M0 0L11 7.5M11 0L0 7.5" stroke="#fff" stroke-width="1.6" />
        <path d="M5.5 0V7.5M0 3.75H11" stroke="#fff" stroke-width="2.2" />
        <path d="M5.5 0V7.5M0 3.75H11" stroke="#cf2734" stroke-width="1.1" />
        <circle cx="17.5" cy="5" r="1" fill="#fff" /><circle cx="19.8" cy="8.2" r="0.9" fill="#fff" />
        <circle cx="16.8" cy="11.5" r="1.1" fill="#fff" /><circle cx="6" cy="12" r="1.3" fill="#fff" />
      </template>
      <!-- VN -->
      <template v-else-if="cc === 'VN'">
        <rect width="24" height="16" fill="#da251d" />
        <polygon points="12,3.5 13.3,7.3 17.3,7.3 14,9.6 15.2,13.4 12,11 8.8,13.4 10,9.6 6.7,7.3 10.7,7.3" fill="#ffcd00" />
      </template>
      <!-- UA -->
      <template v-else-if="cc === 'UA'">
        <rect width="24" height="8" fill="#2166c2" />
        <rect y="8" width="24" height="8" fill="#f6c729" />
      </template>
    </svg>
    <span v-else class="rcode">{{ cc || '—' }}</span>
  </span>
</template>

<style scoped>
.rbadge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  border-radius: 3px;
  overflow: hidden;
  border: 1px solid rgba(15, 23, 42, 0.12);
  background: var(--c-surface);
}
.rbadge.sm { width: 22px; height: 15px; }
.rbadge.md { width: 26px; height: 18px; }
.rflag { width: 100%; height: 100%; display: block; }
.rcode {
  font-family: var(--mono);
  font-size: 9.5px;
  font-weight: 600;
  color: var(--c-text-2);
  letter-spacing: 0.02em;
  line-height: 1;
}
</style>
