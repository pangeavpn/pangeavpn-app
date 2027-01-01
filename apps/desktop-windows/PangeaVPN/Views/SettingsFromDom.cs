using PangeaVPN.Core;

namespace PangeaVPN.Views;

/// <summary>
/// The settings screen's state read off the presenter's tree. Each field is
/// the element it is named after (SettingsViewState documents them), as
/// index.ts left it.
/// </summary>
internal static class SettingsFromDom
{
    // #hub{X}Toggle and #hub{X}Badge, by the method the view keys them on.
    private static readonly (string Id, string Method)[] HubMethods =
    [
        ("DirectIp", "directIp"), ("Reality", "reality"), ("Shadowsocks", "shadowsocks"),
        ("Fronted", "fronted"), ("Normal", "normal"),
    ];

    public static SettingsViewState Build(UiDocument d)
    {
        string? Text(string id) => d[id]?.TextContent;
        bool Shown(string id) => d[id] is { Hidden: false };
        bool On(string id) => d[id]?.Checked == true;
        string Value(string id, string fallback) => d[id]?.Value ?? fallback;

        var hubs = new Dictionary<string, bool>();
        var tests = new Dictionary<string, HubTestState>();
        string? badge = null;
        foreach (var (id, method) in HubMethods)
        {
            hubs[method] = On("hub" + id + "Toggle");
            tests[method] = new HubTestState(
                Shown("hub" + id + "Result") ? Text("hub" + id + "Result") ?? "" : "",
                d["hub" + id + "Result"]?.Attr("data-state") ?? "",
                d["hub" + id + "TestBtn"]?.Disabled == true);
            if (badge is null && Shown("hub" + id + "Badge"))
            {
                badge = method;
            }
        }
        var split = d["splitTunnelState"];
        var regionStyle = d["regionStyleOptions"]?.Elements
            .FirstOrDefault(n => n.Attr("aria-checked") == "true")?.Attr("data-style");
        return new SettingsViewState
        {
            SettingsAccountBar = Shown("settingsAccountBar"),
            AccountBrowserNotice = Shown("accountBrowserNotice"),
            MenuDevicesBtn = Shown("menuDevicesBtn"),
            AccountSubscription = Text("accountSubscription") ?? "—",
            AccountSubscriptionWarn = d["accountSubscription"]?.Has("account-subscription-warn") == true,
            TransportOptions = Value("preferredTransportSelect", "auto"),
            TransportRaceToggle = On("transportRaceToggle"),
            GamingModeToggle = On("gamingModeToggle"),
            HubMethodList = hubs,
            HubTests = tests,
            HubBadge = badge,
            HubActiveText = Text("hubActiveText"),
            DeadDropToggle = On("deadDropToggle"),
            AllowLanToggle = On("allowLanToggle"),
            PostQuantumToggle = On("postQuantumToggle"),
            DnsPresetSelect = Value("dnsPresetSelect", "automatic"),
            CustomDnsInput = Value("customDnsInput", ""),
            WireguardMtuInput = Value("wireguardMtuInput", ""),
            SplitTunnelState = split is null || split.Hidden ? "loaded" : split.Attr("data-state") ?? "loading",
            SplitTunnelToggle = On("splitTunnelToggle"),
            SplitTunnelList = d["splitTunnelList"]?.FindAll(n => n.Checked == true).Count() ?? 0,
            SplitTunnelCidrsInput = Value("splitTunnelCidrsInput", ""),
            LaunchAtStartupToggle = On("launchAtStartupToggle"),
            AutoConnectToggle = On("autoConnectToggle"),
            LockdownToggle = On("lockdownToggle"),
            NotificationsToggle = On("notificationsToggle"),
            PanicWipeToggle = On("panicWipeToggle"),
            HubInTunnelToggle = On("hubInTunnelToggle"),
            LanguageSelect = Value("languageSelect", "system"),
            RegionStyleOptions = regionStyle ?? "tiles",
            SecDeveloper = Shown("secDeveloper"),
            ShowInDockToggle = On("showInDockToggle"),
            SettingsVersion = Text("settingsVersion") ?? "—",
            SetTransportValue = Text("setTransportValue"),
            SetProvisioningValue = Text("setProvisioningValue"),
            SetNetworkValue = Text("setNetworkValue"),
            SetSplitTunnelValue = Text("setSplitTunnelValue"),
            SetStartupValue = Text("setStartupValue"),
            SetNotificationsValue = Text("setNotificationsValue"),
            SetPanicValue = Text("setPanicValue"),
            SetLanguageValue = Text("setLanguageValue"),
            SetAppearanceValue = Text("setAppearanceValue"),
            SetDeveloperValue = Text("setDeveloperValue"),
            TransportPickerValue = Text("transportPickerValue"),
            ProvisioningPickerValue = Text("provisioningPickerValue"),
            SplitTunnelPickerValue = Text("splitTunnelPickerValue"),
        };
    }

    /// <summary>The picker pane index.ts shows in place of the section list, if any.</summary>
    public static string? OpenSubpane(UiDocument d) =>
        new[] { "transportPane", "provisioningPane", "splitTunnelPane" }.FirstOrDefault(id => d[id] is { Hidden: false });
}
