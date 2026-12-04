FROM php:8.3-fpm

LABEL dev.woodev.managed="true"
LABEL dev.woodev.component="php-runtime"
LABEL dev.woodev.php="8.3"

# System packages required by WooDev (ADR-004 acl, Mailpit msmtp, WP-CLI mariadb-client/unzip/less, CA trust)
RUN apt-get update && apt-get install -y --no-install-recommends \
    acl \
    ca-certificates \
    less \
    mariadb-client \
    msmtp \
    unzip \
    && rm -rf /var/lib/apt/lists/*

# PHP extensions required by WordPress & WooCommerce (via official mlocati installer)
COPY --from=mlocati/php-extension-installer:2 /usr/bin/install-php-extensions /usr/local/bin/
RUN install-php-extensions \
    bcmath \
    exif \
    gd \
    imagick \
    intl \
    mysqli \
    opcache \
    pdo_mysql \
    redis \
    soap \
    xdebug \
    zip \
    && mv /usr/local/etc/php/conf.d/docker-php-ext-xdebug.ini /usr/local/etc/php/xdebug.ini.disabled

# Composer 2
COPY --from=composer:2 /usr/bin/composer /usr/local/bin/composer

# WP-CLI (official phar)
RUN curl -fsSL https://raw.githubusercontent.com/wp-cli/builds/gh-pages/phar/wp-cli.phar -o /usr/local/bin/wp \
    && chmod 0755 /usr/local/bin/wp
