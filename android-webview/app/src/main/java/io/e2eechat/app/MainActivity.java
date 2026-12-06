package io.e2eechat.app;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.content.Intent;
import android.graphics.Color;
import android.net.Uri;
import android.os.Bundle;
import android.view.Window;
import android.webkit.CookieManager;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;

public final class MainActivity extends Activity {
    private WebView webView;
    private Uri allowedOrigin;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        configureWindow();

        String chatUrl = getString(R.string.chat_url);
        allowedOrigin = Uri.parse(chatUrl);

        webView = new WebView(this);
        configureWebView(webView);
        setContentView(webView);

        if (savedInstanceState == null) {
            webView.loadUrl(chatUrl);
        } else {
            webView.restoreState(savedInstanceState);
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private void configureWebView(WebView view) {
        view.setBackgroundColor(Color.rgb(11, 20, 26));
        view.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView webView, WebResourceRequest request) {
                return handleNavigation(request != null ? request.getUrl() : null);
            }

            @Override
            @SuppressWarnings("deprecation")
            public boolean shouldOverrideUrlLoading(WebView webView, String url) {
                return handleNavigation(url != null ? Uri.parse(url) : null);
            }
        });
        view.setWebChromeClient(new WebChromeClient());

        WebSettings settings = view.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setDatabaseEnabled(true);
        settings.setAllowFileAccess(false);
        settings.setAllowContentAccess(false);
        settings.setMediaPlaybackRequiresUserGesture(false);
        settings.setBuiltInZoomControls(false);
        settings.setDisplayZoomControls(false);

        CookieManager cookieManager = CookieManager.getInstance();
        cookieManager.setAcceptCookie(true);
        cookieManager.setAcceptThirdPartyCookies(view, false);
    }

    private boolean handleNavigation(Uri targetUri) {
        if (targetUri == null) {
            return true;
        }
        String scheme = targetUri.getScheme();
        if (scheme == null) {
            return true;
        }
        String normalizedScheme = scheme.toLowerCase(java.util.Locale.ROOT);
        if (!"https".equals(normalizedScheme) && !"http".equals(normalizedScheme)) {
            return true;
        }
        if (isAllowedOrigin(targetUri)) {
            return false;
        }
        try {
            Intent externalIntent = new Intent(Intent.ACTION_VIEW, targetUri);
            externalIntent.addCategory(Intent.CATEGORY_BROWSABLE);
            startActivity(externalIntent);
        } catch (RuntimeException ignored) {
            // No browser installed to handle external links.
        }
        return true;
    }

    private boolean isAllowedOrigin(Uri candidate) {
        if (allowedOrigin == null) {
            return false;
        }
        String allowedScheme = allowedOrigin.getScheme();
        String allowedHost = allowedOrigin.getHost();
        if (allowedScheme == null || allowedHost == null) {
            return false;
        }
        if (!allowedScheme.equalsIgnoreCase(candidate.getScheme())) {
            return false;
        }
        if (!allowedHost.equalsIgnoreCase(candidate.getHost())) {
            return false;
        }
        return effectivePort(allowedOrigin) == effectivePort(candidate);
    }

    private static int effectivePort(Uri uri) {
        int port = uri.getPort();
        if (port != -1) {
            return port;
        }
        return "https".equalsIgnoreCase(uri.getScheme()) ? 443 : 80;
    }

    private void configureWindow() {
        Window window = getWindow();
        window.setStatusBarColor(Color.rgb(11, 20, 26));
        window.setNavigationBarColor(Color.rgb(11, 20, 26));
        window.getDecorView().setSystemUiVisibility(0);
    }

    @Override
    protected void onSaveInstanceState(Bundle outState) {
        super.onSaveInstanceState(outState);
        webView.saveState(outState);
    }

    @Override
    public void onBackPressed() {
        if (webView != null && webView.canGoBack()) {
            webView.goBack();
            return;
        }
        super.onBackPressed();
    }

    @Override
    protected void onDestroy() {
        if (webView != null) {
            webView.destroy();
            webView = null;
        }
        super.onDestroy();
    }
}
