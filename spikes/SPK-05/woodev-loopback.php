<?php
/**
 * Plugin Name: WooDev Local Loopback Helper (Managed by WooDev)
 * Description: Routes *.localhost HTTP API loopback requests inside PHP container to Nginx via CURLOPT_CONNECT_TO.
 * Managed-By: woodev
 * Do-Not-Edit: true
 */
if (!defined('ABSPATH')) {
    return;
}

add_action('http_api_curl', function ($handle, $parsed_args, $url) {
    $host = parse_url($url, PHP_URL_HOST);
    if (!is_string($host) || $host === '') {
        return;
    }
    if (!str_ends_with(strtolower($host), '.localhost')) {
        return;
    }
    $scheme = strtolower((string) parse_url($url, PHP_URL_SCHEME));
    $port = parse_url($url, PHP_URL_PORT);
    if (!$port) {
        $port = ($scheme === 'https') ? 443 : 80;
    }
    $targetHost = getenv('WOODEV_NGINX_HOST') ?: 'nginx';
    $entry = sprintf('%s:%d:%s:%d', $host, $port, $targetHost, $port);
    curl_setopt($handle, CURLOPT_CONNECT_TO, [$entry]);
}, 10, 3);
