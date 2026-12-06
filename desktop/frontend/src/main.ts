import { createApp } from 'vue'
import ElementPlus from 'element-plus'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import 'element-plus/dist/index.css'
// 内置字体：不依赖用户系统，保证各平台观感一致。
import '@fontsource-variable/plus-jakarta-sans'
import '@fontsource-variable/noto-sans-sc'
import '@fontsource-variable/jetbrains-mono'
import App from './App.vue'
import { bootstrap } from './store'
import './styles.css'

// 挂载应用：Element Plus 全量注册，中文语言包；随后连接核心。
createApp(App).use(ElementPlus, { locale: zhCn }).mount('#app')
void bootstrap()
