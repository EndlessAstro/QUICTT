package com.endlessastro.quictt.vk

import android.app.Activity
import android.content.Intent
import android.graphics.Color
import android.os.Bundle
import android.view.ViewGroup
import android.webkit.WebView
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView

/**
 * Full-screen, human-in-the-loop VK login. A plain Activity (instead of a
 * Compose Dialog) is used because WebView inside a dialog can fail to render or
 * receive focus on some Android builds. The user signs in and solves any
 * captcha manually; only the resulting access token is returned.
 */
class VkLoginActivity : Activity() {

    private var webView: WebView? = null
    private var delivered = false

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            fitsSystemWindows = true
            setBackgroundColor(Color.WHITE)
        }

        val header = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(40, 32, 24, 16)
        }
        val title = TextView(this).apply {
            text = "Вход в VK"
            textSize = 20f
            setTextColor(Color.parseColor("#0B0F14"))
        }
        header.addView(
            title,
            LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f)
        )
        val close = Button(this).apply {
            text = "Закрыть"
            setOnClickListener { finish() }
        }
        header.addView(close)
        root.addView(header)

        val hint = TextView(this).apply {
            text = "После входа окно закроется автоматически. Капчу решайте как в обычном браузере. Если VK показывает ошибку — вернитесь и выберите режим «VK Teams (авто)»: логин и токен для него не нужны."
            textSize = 13f
            setTextColor(Color.parseColor("#475569"))
            setPadding(40, 0, 24, 16)
        }
        root.addView(hint)

        val view = buildVkWebView(this) { token -> deliver(token) }
        webView = view
        root.addView(
            view,
            LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                0,
                1f
            )
        )
        setContentView(root)
    }

    private fun deliver(token: String) {
        if (delivered || token.isBlank()) return
        delivered = true
        setResult(RESULT_OK, Intent().putExtra(EXTRA_TOKEN, token))
        finish()
    }

    override fun onDestroy() {
        runCatching {
            webView?.stopLoading()
            webView?.destroy()
        }
        webView = null
        super.onDestroy()
    }

    companion object {
        const val EXTRA_TOKEN = "vk_access_token"
    }
}
