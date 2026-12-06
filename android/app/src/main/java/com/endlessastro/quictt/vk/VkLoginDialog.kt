package com.endlessastro.quictt.vk

import android.annotation.SuppressLint
import android.content.Context
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties

private const val VK_AUTH_URL =
    "https://oauth.vk.com/authorize?client_id=6287487&display=mobile" +
        "&redirect_uri=https%3A%2F%2Foauth.vk.com%2Fblank.html" +
        "&response_type=token&scope=messages&state=quictt&v=5.199"
private const val VK_REDIRECT_PREFIX = "https://oauth.vk.com/blank.html"
private const val VK_REDIRECT_PREFIX_RU = "https://oauth.vk.ru/blank.html"
private val VK_AUTH_HEADERS = mapOf(
    "Accept-Language" to "ru-RU,ru;q=0.9,en-US;q=0.8,en;q=0.7"
)

/**
 * Human-in-the-loop VK login. The user signs in (and solves any captcha) inside a
 * regular WebView; only the resulting access token is handed to the core. No
 * automated captcha solving is performed anywhere in this flow.
 */
@Composable
fun VkLoginDialog(
    onDismiss: () -> Unit,
    onToken: (String) -> Unit
) {
    var delivered by remember { mutableStateOf(false) }
    var webView by remember { mutableStateOf<WebView?>(null) }

    Dialog(
        onDismissRequest = onDismiss,
        properties = DialogProperties(usePlatformDefaultWidth = false)
    ) {
        Surface(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.92f)
                .padding(8.dp),
            shape = RoundedCornerShape(16.dp)
        ) {
            Column {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(start = 16.dp, top = 8.dp, end = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween
                ) {
                    Text("Вход в VK", style = MaterialTheme.typography.titleMedium)
                    TextButton(onClick = onDismiss) { Text("Закрыть") }
                }
                Text(
                    "После входа окно закроется автоматически. Капчу решайте как в обычном браузере.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(horizontal = 16.dp)
                )
                AndroidView(
                    modifier = Modifier
                        .fillMaxWidth()
                        .weight(1f)
                        .padding(top = 8.dp),
                    factory = { ctx ->
                        buildVkWebView(ctx) { token ->
                            if (!delivered) {
                                delivered = true
                                onToken(token)
                            }
                        }.also { webView = it }
                    }
                )
            }
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            runCatching {
                webView?.stopLoading()
                webView?.destroy()
            }
        }
    }
}

@SuppressLint("SetJavaScriptEnabled")
internal fun buildVkWebView(context: Context, onToken: (String) -> Unit): WebView {
    return WebView(context).apply {
        settings.javaScriptEnabled = true
        settings.domStorageEnabled = true
        settings.useWideViewPort = true
        settings.loadWithOverviewMode = true
        // Keep the stock WebView user agent: VK serves a reduced/legacy login
        // page to unknown UA suffixes, which ends in "Unknown method passed".

        fun deliver(rawUrl: String?): Boolean {
            val token = rawUrl?.let { VkTokenParser.parse(it) } ?: return false
            onToken(token)
            return true
        }

        webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                if (deliver(request.url.toString())) {
                    view.stopLoading()
                    return true
                }
                return false
            }

            @Deprecated("Deprecated in Java")
            override fun shouldOverrideUrlLoading(view: WebView, url: String): Boolean {
                if (deliver(url)) {
                    view.stopLoading()
                    return true
                }
                return false
            }

            override fun onPageFinished(view: WebView, url: String) {
                if (deliver(url)) return
                if (url.startsWith(VK_REDIRECT_PREFIX) || url.startsWith(VK_REDIRECT_PREFIX_RU)) {
                    view.evaluateJavascript("location.href") { raw ->
                        val decoded = decodeJsString(raw)
                        if (decoded.isNotEmpty()) deliver(decoded)
                    }
                }
            }
        }

        loadUrl(VK_AUTH_URL, VK_AUTH_HEADERS)
    }
}

private fun decodeJsString(raw: String?): String {
    val trimmed = raw?.trim().orEmpty()
    if (trimmed.length < 2 || !trimmed.startsWith("\"") || !trimmed.endsWith("\"")) {
        return trimmed
    }
    return runCatching {
        org.json.JSONTokener(trimmed).nextValue() as? String ?: ""
    }.getOrDefault("")
}
