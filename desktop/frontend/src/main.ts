import { createApp } from 'vue'
import App from './App.vue'
import { bootstrap } from './store'
import './styles.css'

// 挂载应用并连接核心（Tauri 或浏览器 mock）
createApp(App).mount('#app')
void bootstrap()
