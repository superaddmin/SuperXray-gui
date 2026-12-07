#!/bin/bash

red='\033[0;31m'
green='\033[0;32m'
blue='\033[0;34m'
yellow='\033[0;33m'
plain='\033[0m'

xui_folder="${XUI_MAIN_FOLDER:=/usr/local/x-ui}"
xui_service="${XUI_SERVICE:=/etc/systemd/system}"
script_repo="${XUI_SCRIPT_REPO:=superaddmin/SuperXray-gui}"
release_repo="${XUI_RELEASE_REPO:=superaddmin/SuperXray-gui}"
raw_base="https://raw.githubusercontent.com/${script_repo}/main"
release_base="https://github.com/${release_repo}"
release_api="https://api.github.com/repos/${release_repo}"
RELEASE_TAG=""
RELEASE_TAG_SOURCE=""

# Check command exist function
_command_exists() {
    type "$1" &>/dev/null
}

# Fail, log and exit script function
_fail() {
    local msg=${1}
    echo -e "${red}${msg}${plain}"
    exit 2
}

# check root
[[ $EUID -ne 0 ]] && _fail "FATAL ERROR: Please run this script with root privilege."

if _command_exists curl; then
    curl_bin=$(which curl)
else
    _fail "ERROR: Command 'curl' not found."
fi

# Check OS and set release variable
if [[ -f /etc/os-release ]]; then
    # The target system supplies its release metadata at runtime.
    # shellcheck source=/dev/null
    source /etc/os-release
    release=$ID
elif [[ -f /usr/lib/os-release ]]; then
    # shellcheck source=/dev/null
    source /usr/lib/os-release
    release=$ID
else
    _fail "Failed to check the system OS, please contact the author!"
fi
echo "The OS release is: $release"

arch() {
    case "$(uname -m)" in
        x86_64 | x64 | amd64) echo 'amd64' ;;
        armv8* | arm64 | aarch64) echo 'arm64' ;;
        *) echo -e "${red}Unsupported CPU architecture: $(uname -m). SuperXray releases only publish amd64 and arm64.${plain}" >&2; return 1 ;;
    esac
}

package_arch=$(arch) || exit 2
echo "Arch: $package_arch"

# Simple helpers
is_ipv4() {
    [[ "$1" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] && return 0 || return 1
}
is_ipv6() {
    [[ "$1" =~ : ]] && return 0 || return 1
}
is_domain() {
    [[ "$1" =~ ^([A-Za-z0-9](-*[A-Za-z0-9])*\.)+(xn--[a-z0-9]{2,}|[A-Za-z]{2,})$ ]] && return 0 || return 1
}

# Port helpers
is_port_in_use() {
    local port="$1"
    if command -v ss >/dev/null 2>&1; then
        ss -ltn 2>/dev/null | awk -v p=":${port}$" '$4 ~ p {found = 1; exit} END {exit !found}'
        return
    fi
    if command -v netstat >/dev/null 2>&1; then
        netstat -lnt 2>/dev/null | awk -v p=":${port}$" '$4 ~ p {found = 1; exit} END {exit !found}'
        return
    fi
    if command -v lsof >/dev/null 2>&1; then
        lsof -nP "-iTCP:$port" -sTCP:LISTEN >/dev/null 2>&1 && return 0
    fi
    return 1
}

gen_random_string() {
    local length="$1"
    openssl rand -base64 $(( length * 2 )) \
        | tr -dc 'a-zA-Z0-9' \
        | head -c "$length"
}

run_downloaded_script() (
    local url="$1" interpreter="$2" script
    shift 2
    script=$(mktemp) || exit 1
    trap 'rm -f -- "$script"' EXIT
    if ! "$curl_bin" -fLsS -o "$script" "$url" && ! "$curl_bin" -4fLsS -o "$script" "$url"; then
        exit 1
    fi
    [[ -s "$script" ]] || exit 1
    "$interpreter" "$script" "$@"
)

extract_release_tag() {
    grep -m1 '"tag_name":' | sed -E 's/.*"([^"]+)".*/\1/'
}

fetch_latest_release_tag() {
    local ip_opt="$1"
    local curl_args=(-fsSLH "Accept: application/vnd.github+json")
    [[ -n "${ip_opt}" ]] && curl_args=("${ip_opt}" "${curl_args[@]}")
    "$curl_bin" "${curl_args[@]}" "${release_api}/releases/latest" 2>/dev/null | extract_release_tag
}

fetch_first_release_tag() {
    local ip_opt="$1"
    local curl_args=(-fsSLH "Accept: application/vnd.github+json")
    [[ -n "${ip_opt}" ]] && curl_args=("${ip_opt}" "${curl_args[@]}")
    "$curl_bin" "${curl_args[@]}" "${release_api}/releases?per_page=10" 2>/dev/null | extract_release_tag
}

resolve_release_tag() {
    local tag=""

    tag=$(fetch_latest_release_tag "")
    if [[ -n "${tag}" ]]; then
        RELEASE_TAG="${tag}"
        RELEASE_TAG_SOURCE="latest"
        return 0
    fi

    tag=$(fetch_first_release_tag "")
    if [[ -n "${tag}" ]]; then
        RELEASE_TAG="${tag}"
        RELEASE_TAG_SOURCE="release-list"
        return 0
    fi

    tag=$(fetch_latest_release_tag "-4")
    if [[ -n "${tag}" ]]; then
        RELEASE_TAG="${tag}"
        RELEASE_TAG_SOURCE="latest-ipv4"
        return 0
    fi

    tag=$(fetch_first_release_tag "-4")
    if [[ -n "${tag}" ]]; then
        RELEASE_TAG="${tag}"
        RELEASE_TAG_SOURCE="release-list-ipv4"
        return 0
    fi

    return 1
}

install_base() {
    echo -e "${green}Updating and install dependency packages...${plain}"
    case "${release}" in
        ubuntu | debian | armbian)
            apt-get update >/dev/null 2>&1 && apt-get install -y -q cron curl tar tzdata socat ca-certificates openssl >/dev/null 2>&1
        ;;
        fedora | amzn | virtuozzo | rhel | almalinux | rocky | ol)
            dnf -y update >/dev/null 2>&1 && dnf install -y -q cronie curl tar tzdata socat ca-certificates openssl >/dev/null 2>&1
        ;;
        centos)
            if [[ "${VERSION_ID}" =~ ^7 ]]; then
                yum -y update >/dev/null 2>&1 && yum install -y -q cronie curl tar tzdata socat ca-certificates openssl >/dev/null 2>&1
            else
                dnf -y update >/dev/null 2>&1 && dnf install -y -q cronie curl tar tzdata socat ca-certificates openssl >/dev/null 2>&1
            fi
        ;;
        arch | manjaro | parch)
            pacman -Syu >/dev/null 2>&1 && pacman -Syu --noconfirm cronie curl tar tzdata socat ca-certificates openssl >/dev/null 2>&1
        ;;
        opensuse-tumbleweed | opensuse-leap)
            zypper refresh >/dev/null 2>&1 && zypper -q install -y cron curl tar timezone socat ca-certificates openssl >/dev/null 2>&1
        ;;
        alpine)
            apk update >/dev/null 2>&1 && apk add dcron curl tar tzdata socat ca-certificates openssl coreutils >/dev/null 2>&1
        ;;
        *)
            apt-get update >/dev/null 2>&1 && apt install -y -q cron curl tar tzdata socat ca-certificates openssl >/dev/null 2>&1
        ;;
    esac
}

install_acme() {
    echo -e "${green}Installing acme.sh for SSL certificate management...${plain}"
    cd ~ || return 1
    if ! run_downloaded_script https://get.acme.sh sh >/dev/null 2>&1; then
        echo -e "${red}Failed to install acme.sh${plain}"
        return 1
    else
        echo -e "${green}acme.sh installed successfully${plain}"
    fi
    return 0
}


# Issue Let's Encrypt IP certificate with shortlived profile (~6 days validity)
# Requires acme.sh and port 80 open for HTTP-01 challenge
setup_ip_certificate() {
    local ipv4="$1"
    local ipv6="$2"  # optional

    echo -e "${green}Setting up Let's Encrypt IP certificate (shortlived profile)...${plain}"
    echo -e "${yellow}Note: IP certificates are valid for ~6 days and will auto-renew.${plain}"
    echo -e "${yellow}Default listener is port 80. If you choose another port, ensure external port 80 forwards to it.${plain}"

    # Check for acme.sh
    if ! command -v ~/.acme.sh/acme.sh &>/dev/null; then
        if ! install_acme; then
            echo -e "${red}Failed to install acme.sh${plain}"
            return 1
        fi
    fi

    # Validate IP address
    if [[ -z "$ipv4" ]]; then
        echo -e "${red}IPv4 address is required${plain}"
        return 1
    fi

    if ! is_ipv4 "$ipv4"; then
        echo -e "${red}Invalid IPv4 address: $ipv4${plain}"
        return 1
    fi

    # Create certificate directory
    local certDir="/root/cert/ip"
    mkdir -p "$certDir"

    # Build domain arguments
    local domain_args=(-d "$ipv4")
    if [[ -n "$ipv6" ]] && is_ipv6 "$ipv6"; then
        domain_args+=(-d "$ipv6")
        echo -e "${green}Including IPv6 address: ${ipv6}${plain}"
    fi

    # Set reload command for auto-renewal (add || true so it doesn't fail if service stopped)
    local reloadCmd="systemctl restart x-ui 2>/dev/null || rc-service x-ui restart 2>/dev/null || true"

    # Choose port for HTTP-01 listener (default 80, prompt override)
    local WebPort=""
    read -rp "Port to use for ACME HTTP-01 listener (default 80): " WebPort
    WebPort="${WebPort:-80}"
    if ! [[ "${WebPort}" =~ ^[0-9]+$ ]] || ((WebPort < 1 || WebPort > 65535)); then
        echo -e "${red}Invalid port provided. Falling back to 80.${plain}"
        WebPort=80
    fi
    echo -e "${green}Using port ${WebPort} for standalone validation.${plain}"
    if [[ "${WebPort}" -ne 80 ]]; then
        echo -e "${yellow}Reminder: Let's Encrypt still connects on port 80; forward external port 80 to ${WebPort}.${plain}"
    fi

    # Ensure chosen port is available
    while true; do
        if is_port_in_use "${WebPort}"; then
            echo -e "${yellow}Port ${WebPort} is currently in use.${plain}"

            local alt_port=""
            read -rp "Enter another port for acme.sh standalone listener (leave empty to abort): " alt_port
            alt_port="${alt_port// /}"
            if [[ -z "${alt_port}" ]]; then
                echo -e "${red}Port ${WebPort} is busy; cannot proceed.${plain}"
                return 1
            fi
            if ! [[ "${alt_port}" =~ ^[0-9]+$ ]] || ((alt_port < 1 || alt_port > 65535)); then
                echo -e "${red}Invalid port provided.${plain}"
                return 1
            fi
            WebPort="${alt_port}"
            continue
        else
            echo -e "${green}Port ${WebPort} is free and ready for standalone validation.${plain}"
            break
        fi
    done

    # Issue certificate with shortlived profile
    echo -e "${green}Issuing IP certificate for ${ipv4}...${plain}"
    ~/.acme.sh/acme.sh --set-default-ca --server letsencrypt --force >/dev/null 2>&1
    
    if ! ~/.acme.sh/acme.sh --issue \
        "${domain_args[@]}" \
        --standalone \
        --server letsencrypt \
        --certificate-profile shortlived \
        --days 6 \
        --httpport "${WebPort}" \
        --force; then
        echo -e "${red}Failed to issue IP certificate${plain}"
        echo -e "${yellow}Please ensure port ${WebPort} is reachable (or forwarded from external port 80)${plain}"
        # Cleanup acme.sh data for both IPv4 and IPv6 if specified
        rm -rf "$HOME/.acme.sh/${ipv4}" 2>/dev/null
        [[ -n "$ipv6" ]] && rm -rf "$HOME/.acme.sh/${ipv6}" 2>/dev/null
        rm -rf "$certDir" 2>/dev/null
        return 1
    fi

    echo -e "${green}Certificate issued successfully, installing...${plain}"

    # Install certificate
    # Note: acme.sh may report "Reload error" and exit non-zero if reloadcmd fails,
    # but the cert files are still installed. We check for files instead of exit code.
    ~/.acme.sh/acme.sh --installcert -d "${ipv4}" \
        --key-file "${certDir}/privkey.pem" \
        --fullchain-file "${certDir}/fullchain.pem" \
        --reloadcmd "${reloadCmd}" 2>&1 || true

    # Verify certificate files exist (don't rely on exit code - reloadcmd failure causes non-zero)
    if [[ ! -f "${certDir}/fullchain.pem" || ! -f "${certDir}/privkey.pem" ]]; then
        echo -e "${red}Certificate files not found after installation${plain}"
        # Cleanup acme.sh data for both IPv4 and IPv6 if specified
        rm -rf "$HOME/.acme.sh/${ipv4}" 2>/dev/null
        [[ -n "$ipv6" ]] && rm -rf "$HOME/.acme.sh/${ipv6}" 2>/dev/null
        rm -rf "$certDir" 2>/dev/null
        return 1
    fi
    
    echo -e "${green}Certificate files installed successfully${plain}"

    # Enable auto-upgrade for acme.sh (ensures cron job runs)
    ~/.acme.sh/acme.sh --upgrade --auto-upgrade >/dev/null 2>&1

    chmod 600 "$certDir/privkey.pem" 2>/dev/null
    chmod 644 "$certDir/fullchain.pem" 2>/dev/null

    # Configure panel to use the certificate
    echo -e "${green}Setting certificate paths for the panel...${plain}"
    if ! "${xui_folder}/x-ui" cert -webCert "${certDir}/fullchain.pem" -webCertKey "${certDir}/privkey.pem"; then
        echo -e "${yellow}Warning: Could not set certificate paths automatically.${plain}"
        echo -e "${yellow}You may need to set them manually in the panel settings.${plain}"
        echo -e "${yellow}Cert path: ${certDir}/fullchain.pem${plain}"
        echo -e "${yellow}Key path: ${certDir}/privkey.pem${plain}"
    else
        echo -e "${green}Certificate paths set successfully!${plain}"
    fi

    echo -e "${green}IP certificate installed and configured successfully!${plain}"
    echo -e "${green}Certificate valid for ~6 days, auto-renews via acme.sh cron job.${plain}"
    echo -e "${yellow}Panel will automatically restart after each renewal.${plain}"
    return 0
}

# Comprehensive manual SSL certificate issuance via acme.sh
ssl_cert_issue() {
    local existing_port=$1 existing_webBasePath=$2
    
    # check for acme.sh first
    if ! command -v ~/.acme.sh/acme.sh &>/dev/null; then
        echo "acme.sh could not be found. Installing now..."
        cd ~ || return 1
        if ! run_downloaded_script https://get.acme.sh sh; then
            echo -e "${red}Failed to install acme.sh${plain}"
            return 1
        else
            echo -e "${green}acme.sh installed successfully${plain}"
        fi
    fi

    # get the domain here, and we need to verify it
    local domain=""
    while true; do
        read -rp "Please enter your domain name: " domain
        domain="${domain// /}"  # Trim whitespace
        
        if [[ -z "$domain" ]]; then
            echo -e "${red}Domain name cannot be empty. Please try again.${plain}"
            continue
        fi
        
        if ! is_domain "$domain"; then
            echo -e "${red}Invalid domain format: ${domain}. Please enter a valid domain name.${plain}"
            continue
        fi
        
        break
    done
    echo -e "${green}Your domain is: ${domain}, checking it...${plain}"
    SSL_ISSUED_DOMAIN="${domain}"

    # detect existing certificate and reuse it if present
    local cert_exists=0
    if ~/.acme.sh/acme.sh --list 2>/dev/null | awk '{print $1}' | grep -Fxq "${domain}"; then
        cert_exists=1
        local certInfo
        certInfo=$(~/.acme.sh/acme.sh --list 2>/dev/null | grep -F "${domain}")
        echo -e "${yellow}Existing certificate found for ${domain}, will reuse it.${plain}"
        [[ -n "${certInfo}" ]] && echo "$certInfo"
    else
        echo -e "${green}Your domain is ready for issuing certificates now...${plain}"
    fi

    # create a directory for the certificate
    certPath="/root/cert/${domain}"
    if [ ! -d "$certPath" ]; then
        mkdir -p "$certPath"
    else
        rm -rf "$certPath"
        mkdir -p "$certPath"
    fi

    # get the port number for the standalone server
    local WebPort=""
    read -rp "Please choose which port to use (default is 80): " WebPort
    WebPort="${WebPort:-80}"
    if ! [[ "${WebPort}" =~ ^[0-9]+$ ]] || ((WebPort < 1 || WebPort > 65535)); then
        echo -e "${yellow}Your input ${WebPort} is invalid, will use default port 80.${plain}"
        WebPort=80
    fi
    echo -e "${green}Will use port: ${WebPort} to issue certificates. Please make sure this port is open.${plain}"

    # Stop panel temporarily
    echo -e "${yellow}Stopping panel temporarily...${plain}"
    systemctl stop x-ui 2>/dev/null || rc-service x-ui stop 2>/dev/null

    if [[ ${cert_exists} -eq 0 ]]; then
        # issue the certificate
        ~/.acme.sh/acme.sh --set-default-ca --server letsencrypt --force
        if ! ~/.acme.sh/acme.sh --issue -d "${domain}" --listen-v6 --standalone --httpport "${WebPort}" --force; then
            echo -e "${red}Issuing certificate failed, please check logs.${plain}"
            rm -rf "$HOME/.acme.sh/${domain}"
            systemctl start x-ui 2>/dev/null || rc-service x-ui start 2>/dev/null
            return 1
        else
            echo -e "${green}Issuing certificate succeeded, installing certificates...${plain}"
        fi
    else
        echo -e "${green}Using existing certificate, installing certificates...${plain}"
    fi

    # Setup reload command
    reloadCmd="systemctl restart x-ui || rc-service x-ui restart"
    echo -e "${green}Default --reloadcmd for ACME is: ${yellow}systemctl restart x-ui || rc-service x-ui restart${plain}"
    echo -e "${green}This command will run on every certificate issue and renew.${plain}"
    read -rp "Would you like to modify --reloadcmd for ACME? (y/n): " setReloadcmd
    if [[ "$setReloadcmd" == "y" || "$setReloadcmd" == "Y" ]]; then
        echo -e "\n${green}\t1.${plain} Preset: systemctl reload nginx ; systemctl restart x-ui"
        echo -e "${green}\t2.${plain} Input your own command"
        echo -e "${green}\t0.${plain} Keep default reloadcmd"
        read -rp "Choose an option: " choice
        case "$choice" in
        1)
            echo -e "${green}Reloadcmd is: systemctl reload nginx ; systemctl restart x-ui${plain}"
            reloadCmd="systemctl reload nginx ; systemctl restart x-ui"
            ;;
        2)
            echo -e "${yellow}It's recommended to put x-ui restart at the end${plain}"
            read -rp "Please enter your custom reloadcmd: " reloadCmd
            echo -e "${green}Reloadcmd is: ${reloadCmd}${plain}"
            ;;
        *)
            echo -e "${green}Keeping default reloadcmd${plain}"
            ;;
        esac
    fi

    # install the certificate
    local installOutput=""
    installOutput=$(~/.acme.sh/acme.sh --installcert -d "${domain}" \
        --key-file "/root/cert/${domain}/privkey.pem" \
        --fullchain-file "/root/cert/${domain}/fullchain.pem" --reloadcmd "${reloadCmd}" 2>&1)
    local installRc=$?
    echo "${installOutput}"

    local installWroteFiles=0
    if echo "${installOutput}" | grep -q "Installing key to:" && echo "${installOutput}" | grep -q "Installing full chain to:"; then
        installWroteFiles=1
    fi

    if [[ -f "/root/cert/${domain}/privkey.pem" && -f "/root/cert/${domain}/fullchain.pem" && ( ${installRc} -eq 0 || ${installWroteFiles} -eq 1 ) ]]; then
        echo -e "${green}Installing certificate succeeded, enabling auto renew...${plain}"
    else
        echo -e "${red}Installing certificate failed, exiting.${plain}"
        if [[ ${cert_exists} -eq 0 ]]; then
            rm -rf "$HOME/.acme.sh/${domain}"
        fi
        systemctl start x-ui 2>/dev/null || rc-service x-ui start 2>/dev/null
        return 1
    fi

    # enable auto-renew
    if ! ~/.acme.sh/acme.sh --upgrade --auto-upgrade; then
        echo -e "${yellow}Auto renew setup had issues, certificate details:${plain}"
        ls -lah "/root/cert/${domain}/"
        chmod 600 "$certPath/privkey.pem"
        chmod 644 "$certPath/fullchain.pem"
    else
        echo -e "${green}Auto renew succeeded, certificate details:${plain}"
        ls -lah "/root/cert/${domain}/"
        chmod 600 "$certPath/privkey.pem"
        chmod 644 "$certPath/fullchain.pem"
    fi

    # Restart panel
    systemctl start x-ui 2>/dev/null || rc-service x-ui start 2>/dev/null

    # Prompt user to set panel paths after successful certificate installation
    read -rp "Would you like to set this certificate for the panel? (y/n): " setPanel
    if [[ "$setPanel" == "y" || "$setPanel" == "Y" ]]; then
        local webCertFile="/root/cert/${domain}/fullchain.pem"
        local webKeyFile="/root/cert/${domain}/privkey.pem"

        if [[ -f "$webCertFile" && -f "$webKeyFile" ]]; then
            "${xui_folder}/x-ui" cert -webCert "$webCertFile" -webCertKey "$webKeyFile"
            echo -e "${green}Certificate paths set for the panel${plain}"
            echo -e "${green}Certificate File: $webCertFile${plain}"
            echo -e "${green}Private Key File: $webKeyFile${plain}"
            echo ""
            echo -e "${green}Access URL: https://${domain}:${existing_port}/${existing_webBasePath}${plain}"
            echo -e "${yellow}Panel will restart to apply SSL certificate...${plain}"
            systemctl restart x-ui 2>/dev/null || rc-service x-ui restart 2>/dev/null
        else
            echo -e "${red}Error: Certificate or private key file not found for domain: $domain.${plain}"
        fi
    else
        echo -e "${yellow}Skipping panel path setting.${plain}"
    fi
    
    return 0
}
# Unified interactive SSL setup (domain or IP)
# Sets global `SSL_HOST` to the chosen domain/IP
prompt_and_setup_ssl() {
    local server_ip="$1"

    local ssl_choice=""

    echo -e "${yellow}Choose SSL certificate setup method:${plain}"
    echo -e "${green}1.${plain} Let's Encrypt for Domain (90-day validity, auto-renews)"
    echo -e "${green}2.${plain} Let's Encrypt for IP Address (6-day validity, auto-renews)"
    echo -e "${green}3.${plain} Custom SSL Certificate (Path to existing files)"
    echo -e "${blue}Note:${plain} Options 1 & 2 require port 80 open. Option 3 requires manual paths."
    read -rp "Choose an option (default 2 for IP): " ssl_choice
    ssl_choice="${ssl_choice// /}"  # Trim whitespace
    
    # Default to 2 (IP cert) if input is empty or invalid (not 1 or 3)
    if [[ "$ssl_choice" != "1" && "$ssl_choice" != "3" ]]; then
        ssl_choice="2"
    fi

    case "$ssl_choice" in
    1)
        # User chose Let's Encrypt domain option
        echo -e "${green}Using Let's Encrypt for domain certificate...${plain}"
        if ssl_cert_issue "$2" "$3"; then
            local cert_domain="${SSL_ISSUED_DOMAIN}"
            if [[ -z "${cert_domain}" ]]; then
                cert_domain=$(~/.acme.sh/acme.sh --list 2>/dev/null | tail -1 | awk '{print $1}')
            fi

            if [[ -n "${cert_domain}" ]]; then
                SSL_HOST="${cert_domain}"
                echo -e "${green}✓ SSL certificate configured successfully with domain: ${cert_domain}${plain}"
            else
                echo -e "${yellow}SSL setup may have completed, but domain extraction failed${plain}"
                SSL_HOST="${server_ip}"
            fi
        else
            echo -e "${red}SSL certificate setup failed for domain mode.${plain}"
            SSL_HOST="${server_ip}"
        fi
        ;;
    2)
        # User chose Let's Encrypt IP certificate option
        echo -e "${green}Using Let's Encrypt for IP certificate (shortlived profile)...${plain}"
        
        # Ask for optional IPv6
        local ipv6_addr=""
        read -rp "Do you have an IPv6 address to include? (leave empty to skip): " ipv6_addr
        ipv6_addr="${ipv6_addr// /}"  # Trim whitespace
        
        # Stop panel if running (port 80 needed)
        if [[ $release == "alpine" ]]; then
            rc-service x-ui stop >/dev/null 2>&1
        else
            systemctl stop x-ui >/dev/null 2>&1
        fi
        
        if setup_ip_certificate "${server_ip}" "${ipv6_addr}"; then
            SSL_HOST="${server_ip}"
            echo -e "${green}✓ Let's Encrypt IP certificate configured successfully${plain}"
        else
            echo -e "${red}✗ IP certificate setup failed. Please check port 80 is open.${plain}"
            SSL_HOST="${server_ip}"
        fi
        
        # Restart panel after SSL is configured (restart applies new cert settings)
        if [[ $release == "alpine" ]]; then
            rc-service x-ui restart >/dev/null 2>&1
        else
            systemctl restart x-ui >/dev/null 2>&1
        fi

        ;;
    3)
        # User chose Custom Paths (User Provided) option
        echo -e "${green}Using custom existing certificate...${plain}"
        local custom_cert=""
        local custom_key=""
        local custom_domain=""

        # 3.1 Request Domain to compose Panel URL later
        read -rp "Please enter domain name certificate issued for: " custom_domain
        custom_domain="${custom_domain// /}" # Remove spaces

        # 3.2 Loop for Certificate Path
        while true; do
            read -rp "Input certificate path (keywords: .crt / fullchain): " custom_cert
            # Strip quotes if present
            custom_cert=$(echo "$custom_cert" | tr -d '"' | tr -d "'")

            if [[ -f "$custom_cert" && -r "$custom_cert" && -s "$custom_cert" ]]; then
                break
            elif [[ ! -f "$custom_cert" ]]; then
                echo -e "${red}Error: File does not exist! Try again.${plain}"
            elif [[ ! -r "$custom_cert" ]]; then
                echo -e "${red}Error: File exists but is not readable (check permissions)!${plain}"
            else
                echo -e "${red}Error: File is empty!${plain}"
            fi
        done

        # 3.3 Loop for Private Key Path
        while true; do
            read -rp "Input private key path (keywords: .key / privatekey): " custom_key
            # Strip quotes if present
            custom_key=$(echo "$custom_key" | tr -d '"' | tr -d "'")

            if [[ -f "$custom_key" && -r "$custom_key" && -s "$custom_key" ]]; then
                break
            elif [[ ! -f "$custom_key" ]]; then
                echo -e "${red}Error: File does not exist! Try again.${plain}"
            elif [[ ! -r "$custom_key" ]]; then
                echo -e "${red}Error: File exists but is not readable (check permissions)!${plain}"
            else
                echo -e "${red}Error: File is empty!${plain}"
            fi
        done

        # 3.4 Apply Settings via x-ui binary
        "${xui_folder}/x-ui" cert -webCert "$custom_cert" -webCertKey "$custom_key" >/dev/null 2>&1

        # Set SSL_HOST for composing Panel URL
        if [[ -n "$custom_domain" ]]; then
            SSL_HOST="$custom_domain"
        else
            SSL_HOST="${server_ip}"
        fi

        echo -e "${green}✓ Custom certificate paths applied.${plain}"
        echo -e "${yellow}Note: You are responsible for renewing these files externally.${plain}"

        systemctl restart x-ui >/dev/null 2>&1 || rc-service x-ui restart >/dev/null 2>&1
        ;;
    *)
        echo -e "${red}Invalid option. Skipping SSL setup.${plain}"
        SSL_HOST="${server_ip}"
        ;;
    esac
}

read_panel_settings() {
    local settings line value initialize_path=auto path_found=false cert_found=false
    settings=$("${xui_folder}/x-ui" setting -show -getCert) || return 1
    existing_port=""
    existing_hasDefaultCredential=""
    while IFS= read -r line; do
        value=${line#*:}
        value=${value# }
        case "$line" in
            port:*) existing_port=$value ;;
            hasDefaultCredential:*) existing_hasDefaultCredential=$value ;;
            webBasePath:*) existing_webBasePath=${value#/}; path_found=true ;;
            initializeWebBasePath:*) initialize_path=$value ;;
            cert:*) existing_cert=$value; cert_found=true ;;
            'get '*' failed, error info:'*) return 1 ;;
        esac
    done <<< "$settings"
    [[ $path_found == true && $cert_found == true ]] || return 1
    [[ $existing_hasDefaultCredential == true || $existing_hasDefaultCredential == false ]] || return 1
    [[ $existing_port =~ ^[1-9][0-9]{0,4}$ ]] && (( existing_port <= 65535 )) || return 1
    case "$initialize_path" in
        true) existing_webBasePath="" ;;
        false|auto) ;; # Older releases only report the effective path.
        *) return 1 ;;
    esac
}

config_after_update() {
    local existing_hasDefaultCredential existing_webBasePath existing_port existing_cert
    if ! read_panel_settings; then
        echo 'Unable to read complete panel settings. Update cancelled.' >&2
        return 1
    fi
    "${xui_folder}/x-ui" migrate || return 1
    
    # Get server IP
    local URL_lists=(
        "https://api4.ipify.org"
        "https://ipv4.icanhazip.com"
        "https://v4.api.ipinfo.io/ip"
        "https://ipv4.myexternalip.com/raw"
        "https://4.ident.me"
        "https://check-host.net/ip"
    )
    local server_ip=""
    for ip_address in "${URL_lists[@]}"; do
        local response http_code ip_result
        response=$(curl -s -w "\n%{http_code}" --max-time 3 "${ip_address}" 2>/dev/null)
        http_code=$(echo "$response" | tail -n1)
        ip_result=$(echo "$response" | head -n-1 | tr -d '[:space:]')
        if [[ "${http_code}" == "200" && -n "${ip_result}" ]]; then
            server_ip="${ip_result}"
            break
        fi
    done
    
    if [[ -z $existing_webBasePath ]]; then
        echo -e "${yellow}WebBasePath is empty or the root path. Generating a new one...${plain}"
        local config_webBasePath
        config_webBasePath=$(gen_random_string 18)
        "${xui_folder}/x-ui" setting -webBasePath "${config_webBasePath}" || return 1
        existing_webBasePath="${config_webBasePath}"
        echo -e "${green}New WebBasePath: ${config_webBasePath}${plain}"
    fi
    
    # Check and prompt for SSL if missing
    if [[ -z "$existing_cert" ]]; then
        echo ""
        echo -e "${red}═══════════════════════════════════════════${plain}"
        echo -e "${red}      ⚠ NO SSL CERTIFICATE DETECTED ⚠     ${plain}"
        echo -e "${red}═══════════════════════════════════════════${plain}"
        echo -e "${yellow}For security, SSL certificate is MANDATORY for all panels.${plain}"
        echo -e "${yellow}Let's Encrypt now supports both domains and IP addresses!${plain}"
        echo ""
        
        if [[ -z "${server_ip}" ]]; then
            echo -e "${red}Failed to detect server IP${plain}"
            echo -e "${yellow}Please configure SSL manually using: x-ui${plain}"
            return
        fi
        
        # Prompt and setup SSL (domain or IP)
        prompt_and_setup_ssl "${server_ip}" "${existing_port}" "${existing_webBasePath}"
        
        echo ""
        echo -e "${green}═══════════════════════════════════════════${plain}"
        echo -e "${green}     Panel Access Information              ${plain}"
        echo -e "${green}═══════════════════════════════════════════${plain}"
        echo -e "${green}Access URL: https://${SSL_HOST}:${existing_port}/${existing_webBasePath}${plain}"
        echo -e "${green}═══════════════════════════════════════════${plain}"
        echo -e "${yellow}⚠ SSL Certificate: Enabled and configured${plain}"
    else
        echo -e "${green}SSL certificate is already configured${plain}"
        # Show access URL with existing certificate
        local cert_domain
        cert_domain=$(basename "$(dirname "$existing_cert")")
        echo ""
        echo -e "${green}═══════════════════════════════════════════${plain}"
        echo -e "${green}     Panel Access Information              ${plain}"
        echo -e "${green}═══════════════════════════════════════════${plain}"
        echo -e "${green}Access URL: https://${cert_domain}:${existing_port}/${existing_webBasePath}${plain}"
        echo -e "${green}═══════════════════════════════════════════${plain}"
    fi
}

create_release_stage() {
    xui_folder=$(readlink -f -- "$xui_folder") || return 1
    [[ -n "$xui_folder" && "$xui_folder" != / ]] || return 1
    if [[ -d "$xui_folder" && ! -f "$xui_folder/x-ui" && -n "$(ls -A -- "$xui_folder")" ]]; then
        echo "Installation directory contains unrelated files: $xui_folder" >&2
        return 1
    fi
    release_stage=$(mktemp -d "${xui_folder}.stage.XXXXXX") || return 1
    trap finish_release EXIT
    release_switched=false
    release_was_running=false
    release_unit="${xui_service}/x-ui.service"
    [[ $release != alpine ]] || release_unit=/etc/init.d/x-ui
    if [[ -e "$release_unit" ]]; then cp -a -- "$release_unit" "$release_stage/old-unit" || return 1; fi
    if [[ -e /usr/bin/x-ui ]]; then cp -a -- /usr/bin/x-ui "$release_stage/old-cli" || return 1; fi
}

extract_release() {
    mkdir -- "$release_stage/unpacked" || return 1
    tar -xzf "$release_stage/release.tar.gz" -C "$release_stage/unpacked" || return 1
    local root="$release_stage/unpacked/x-ui"
    [[ -d "$root" && ! -L "$root" && ! -L "$root/bin" ]] || return 1
    local member
    for member in "$root/x-ui" "$root/bin/xray-linux-$package_arch"; do
        [[ -f "$member" && ! -L "$member" && -s "$member" ]] || return 1
        chmod +x -- "$member" || return 1
    done
}

switch_release() {
    if [[ -e "$xui_folder" ]]; then
        local next="$release_stage/unpacked/x-ui"
        local packaged_generic_unit=false
        [[ ! -f "$next/x-ui.service" ]] || packaged_generic_unit=true
        cp -an -- "$xui_folder/." "$next/" || return 1
        if [[ $packaged_generic_unit == false ]]; then
            rm -f -- "$next/x-ui.service" || return 1
        fi
        mv -T -- "$xui_folder" "$release_stage/previous" || return 1
    fi
    mv -T -- "$release_stage/unpacked/x-ui" "$xui_folder" || return 1
    release_switched=true
}

finish_release() {
    local status=$?
    if (( status != 0 )); then
        if [[ $release_switched == true ]]; then
            if [[ $release == alpine ]]; then rc-service x-ui stop; else systemctl stop x-ui; fi
            mv -T -- "$xui_folder" "$release_stage/failed" || return 1
            local old destination
            for old in old-cli old-unit; do
                if [[ $old == old-cli ]]; then destination=/usr/bin/x-ui; else destination=$release_unit; fi
                if [[ -e "$release_stage/$old" ]]; then
                    cp -a -- "$release_stage/$old" "$destination" || return 1
                else
                    rm -f -- "$destination" || return 1
                fi
            done
            [[ $release == alpine ]] || systemctl daemon-reload
        fi
        if [[ -d "$release_stage/previous" ]]; then
            mv -T -- "$release_stage/previous" "$xui_folder" || return 1
        fi
        if [[ $release_was_running == true ]]; then
            if [[ $release == alpine ]]; then rc-service x-ui start; else systemctl start x-ui; fi
        fi
    fi
    rm -rf -- "${release_stage:?}"
}

configure_unit_path() {
    [[ $xui_folder != /usr/local/x-ui ]] || return 0
    local line dir_value exec_value shell_value
    dir_value=$(printf '%s' "$xui_folder" | sed 's/%/%%/g')
    exec_value=$(printf '%s' "$dir_value" | sed 's/\\/\\\\/g; s/"/\\"/g; s/\$/$$/g')
    shell_value=$(printf '%s' "$xui_folder" | sed "s/'/'\\\\''/g")
    while IFS= read -r line || [[ -n "$line" ]]; do
        case "$release:$line" in
            alpine:command=*) printf "command='%s/x-ui'\n" "$shell_value" ;;
            alpine:*'cd /usr/local/x-ui'*) printf "    cd '%s' || return 1\n" "$shell_value" ;;
            *:WorkingDirectory=*) printf 'WorkingDirectory=%s\n' "$dir_value" ;;
            *:ExecStart=*) printf 'ExecStart="%s/x-ui"\n' "$exec_value" ;;
            *) printf '%s\n' "$line" ;;
        esac
    done < "$release_unit" > "$release_stage/rendered-unit" || return 1
    cat "$release_stage/rendered-unit" > "$release_unit"
}

install_release_menu() {
    local target=/usr/bin/x-ui
    if [[ $xui_folder == /usr/local/x-ui ]]; then
        install -m 755 "$release_stage/menu.sh" "$target"
        return
    fi
    install -m 755 "$release_stage/menu.sh" "$xui_folder/x-ui.sh" || return 1
    {
        printf '#!/bin/bash\nexport XUI_MAIN_FOLDER=%q\n' "$xui_folder"
        printf 'export XUI_MENU_TARGET=%q\n' "$xui_folder/x-ui.sh"
        printf 'exec %q "$@"\n' "$xui_folder/x-ui.sh"
    } > "$release_stage/launcher" || return 1
    install -m 755 "$release_stage/launcher" "$target"
}

stop_release_service() {
    if [[ $release == alpine ]]; then
        if rc-service x-ui status >/dev/null 2>&1; then
            release_was_running=true
            rc-service x-ui stop || return 1
        fi
    elif systemctl is-active --quiet x-ui; then
        release_was_running=true
        systemctl stop x-ui || return 1
    fi
}

update_x-ui() {
    create_release_stage || exit 1
    
    if [ -f "${xui_folder}/x-ui" ]; then
        current_xui_version=$("${xui_folder}/x-ui" -v)
        echo -e "${green}Current x-ui version: ${current_xui_version}${plain}"
    else
        _fail "ERROR: Current x-ui version: unknown"
    fi
    
    echo -e "${green}Downloading new x-ui version...${plain}"
    
    if ! resolve_release_tag || [[ -z "${RELEASE_TAG}" ]]; then
        _fail "ERROR: Failed to fetch x-ui version, it may be due to GitHub API restrictions, please try it later"
    fi
    tag_version="${RELEASE_TAG}"
    echo -e "Got x-ui latest version: ${tag_version}, beginning the installation..."
    if ! "$curl_bin" -fLRo "$release_stage/release.tar.gz" "${release_base}/releases/download/${tag_version}/x-ui-linux-${package_arch}.tar.gz" 2>/dev/null; then
        echo -e "${yellow}Trying to fetch version with IPv4...${plain}"
        if ! "$curl_bin" -4fLRo "$release_stage/release.tar.gz" "${release_base}/releases/download/${tag_version}/x-ui-linux-${package_arch}.tar.gz" 2>/dev/null; then
            _fail "ERROR: Failed to download x-ui, please be sure that your server can access GitHub"
        fi
    fi
    
    if ! extract_release; then
        _fail "ERROR: Invalid release archive, update cancelled."
    fi
    if [[ ! -f "$release_unit" ]]; then
        _fail "ERROR: Existing service unit not found."
    fi
    raw_base="https://raw.githubusercontent.com/${script_repo}/${tag_version}"
    if ! "$curl_bin" -fLRo "$release_stage/menu.sh" "${raw_base}/x-ui.sh" &&
       ! "$curl_bin" -4fLRo "$release_stage/menu.sh" "${raw_base}/x-ui.sh"; then
        _fail "ERROR: Failed to download x-ui.sh."
    fi
    stop_release_service || exit 1

    switch_release || exit 1
    cd "$xui_folder" || exit 1
    install_release_menu || exit 1
    mkdir -p /var/log/x-ui >/dev/null 2>&1
    
    echo -e "${green}Changing owner...${plain}"
    chown -R root:root "${xui_folder}" >/dev/null 2>&1
    
    if [ -f "${xui_folder}/bin/config.json" ]; then
        echo -e "${green}Changing on config file permissions...${plain}"
        chmod 640 "${xui_folder}/bin/config.json" >/dev/null 2>&1
    fi
    
    if [[ $release == "alpine" ]]; then
        echo -e "${green}Downloading and installing startup unit x-ui.rc...${plain}"
        if ! "$curl_bin" -fLRo /etc/init.d/x-ui "${raw_base}/x-ui.rc" >/dev/null 2>&1; then
            if ! "$curl_bin" -4fLRo /etc/init.d/x-ui "${raw_base}/x-ui.rc" >/dev/null 2>&1; then
                _fail "ERROR: Failed to download startup unit x-ui.rc, please be sure that your server can access GitHub"
            fi
        fi
        configure_unit_path || exit 1
        chmod +x /etc/init.d/x-ui >/dev/null 2>&1
        chown root:root /etc/init.d/x-ui >/dev/null 2>&1
        rc-update add x-ui >/dev/null 2>&1 || exit 1
    else
        if [ -f "x-ui.service" ]; then
            echo -e "${green}Installing systemd unit...${plain}"
            if ! cp -f x-ui.service "${xui_service}/" >/dev/null 2>&1; then
                echo -e "${red}Failed to copy x-ui.service${plain}"
                exit 1
            fi
        else
            service_installed=false
            case "${release}" in
                ubuntu | debian | armbian)
                    if [ -f "x-ui.service.debian" ]; then
                        echo -e "${green}Installing debian-like systemd unit...${plain}"
                        if cp -f x-ui.service.debian "${xui_service}/x-ui.service" >/dev/null 2>&1; then
                            service_installed=true
                        fi
                    fi
                ;;
                arch | manjaro | parch)
                    if [ -f "x-ui.service.arch" ]; then
                        echo -e "${green}Installing arch-like systemd unit...${plain}"
                        if cp -f x-ui.service.arch "${xui_service}/x-ui.service" >/dev/null 2>&1; then
                            service_installed=true
                        fi
                    fi
                ;;
                *)
                    if [ -f "x-ui.service.rhel" ]; then
                        echo -e "${green}Installing rhel-like systemd unit...${plain}"
                        if cp -f x-ui.service.rhel "${xui_service}/x-ui.service" >/dev/null 2>&1; then
                            service_installed=true
                        fi
                    fi
                ;;
            esac
            
            # If service file not found in tar.gz, download from GitHub
            if [ "$service_installed" = false ]; then
                echo -e "${yellow}Service files not found in tar.gz, downloading from GitHub...${plain}"
                local service_suffix
                case "$release" in
                    ubuntu | debian | armbian) service_suffix=debian ;;
                    arch | manjaro | parch) service_suffix=arch ;;
                    *) service_suffix=rhel ;;
                esac
                if ! "$curl_bin" -4fLRo "$xui_service/x-ui.service" "$raw_base/x-ui.service.$service_suffix" >/dev/null 2>&1; then
                    echo -e "${red}Failed to install x-ui.service from GitHub${plain}"
                    exit 1
                fi
            fi
        fi
        configure_unit_path || exit 1
        chown root:root "${xui_service}/x-ui.service" >/dev/null 2>&1
        chmod 644 "${xui_service}/x-ui.service" >/dev/null 2>&1
        systemctl daemon-reload >/dev/null 2>&1 || exit 1
        systemctl enable x-ui >/dev/null 2>&1 || exit 1
    fi
    
    config_after_update || exit 1
    if [[ $release == alpine ]]; then
        rc-service x-ui start >/dev/null 2>&1 || exit 1
    else
        systemctl start x-ui >/dev/null 2>&1 || exit 1
    fi
    
    echo -e "${green}x-ui ${tag_version}${plain} updating finished, it is running now..."
    echo -e ""
    echo -e "┌────────────────────────────────────────────────────────────┐
│  ${blue}x-ui 管理命令（子命令）:${plain}                              │
│                                                            │
│  ${blue}x-ui${plain}                       - 打开交互式管理菜单       │
│  ${blue}x-ui start${plain}                 - 启动面板服务             │
│  ${blue}x-ui stop${plain}                  - 停止面板服务             │
│  ${blue}x-ui restart${plain}               - 重启面板服务             │
│  ${blue}x-ui restart-xray${plain}          - 仅重启 Xray 内核         │
│  ${blue}x-ui status${plain}                - 查看运行状态             │
│  ${blue}x-ui settings${plain}              - 查看当前配置             │
│  ${blue}x-ui enable${plain}                - 开启开机自启             │
│  ${blue}x-ui disable${plain}               - 关闭开机自启             │
│  ${blue}x-ui log${plain}                   - 查看面板日志             │
│  ${blue}x-ui banlog${plain}                - 查看 fail2ban 封禁日志   │
│  ${blue}x-ui update${plain}                - 更新面板程序             │
│  ${blue}x-ui update-all-geofiles${plain}   - 更新 GeoIP/GeoSite 数据  │
│  ${blue}x-ui legacy${plain}                - 安装指定历史版本         │
│  ${blue}x-ui install${plain}               - 安装面板                 │
│  ${blue}x-ui uninstall${plain}             - 卸载面板                 │
└────────────────────────────────────────────────────────────┘"
}

echo -e "${green}Running...${plain}"
install_base
update_x-ui
