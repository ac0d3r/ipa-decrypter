import js from '@eslint/js'
import prettier from 'eslint-config-prettier/flat'
import vue from 'eslint-plugin-vue'
import globals from 'globals'

export default [
  { ignores: ['dist/'] },
  js.configs.recommended,
  ...vue.configs['flat/recommended'],
  {
    languageOptions: { globals: globals.browser },
    rules: {
      // A local named like an outer binding (say, i18n's t) hides it.
      'no-shadow': 'error',
      'no-empty': ['error', { allowEmptyCatch: true }],
    },
  },
  {
    // Route views are referenced by the router, never as template tags.
    files: ['src/views/**/*.vue'],
    rules: { 'vue/multi-word-component-names': 'off' },
  },
  {
    files: ['*.config.js'],
    languageOptions: { globals: globals.node },
  },
  // Last: turns off rules that would fight Prettier's formatting.
  prettier,
]
