import { createApp } from 'vue'
import './styles/tokens.css'
import './style.css'
import App from './App.vue'
import StyleguidePreview from './components/ui/StyleguidePreview.vue'

const isStyleguide = window.location.search.includes('styleguide=1')
createApp(isStyleguide ? StyleguidePreview : App).mount('#app')
