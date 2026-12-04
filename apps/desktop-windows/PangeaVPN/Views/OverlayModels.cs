using PangeaVPN.Controls;

namespace PangeaVPN.Views;

/// <summary>One node of a region in the picker's disclosure (.region-node).</summary>
public sealed record PickerNode(string Id, string? Badge, LoadInfo? Load);

/// <summary>A region row of the picker: buildRegionRow(region, true), plus its nodes when it has more than one.</summary>
public sealed record PickerRegion(RegionRow Row, IReadOnlyList<PickerNode> Nodes, bool Expanded = false);

/// <summary>A .region-group-heading and its rows ("Recent", "All regions", "Exit regions").</summary>
public sealed record PickerGroup(string Heading, IReadOnlyList<PickerRegion> Regions);

/// <summary>What #serverPickerOverlayList shows: groups, or the empty notice.</summary>
public sealed record ServerPickerState(IReadOnlyList<PickerGroup> Groups, string? Empty = null);

/// <summary>A row of the device list (.device-item).</summary>
public sealed record DeviceRow(string Id, string Name, string Added, bool IsCurrent);

/// <summary>A multihop entry chip (.multihop-chip): null Country is the Automatic chip.</summary>
public sealed record EntryChip(string Key, string? Country, string Name, bool Selected, bool Blocked, string? Title = null);
