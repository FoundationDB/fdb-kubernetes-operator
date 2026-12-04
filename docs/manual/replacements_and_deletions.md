# Replacements and Deletions

The operator has two different strategies it can use on process groups that are in an undesired state: replacement and deletion.
Deletion is also known as (pod) recreation.
In the case of replacement, the operator will create a brand new process group, move data off of the old process group, and delete the resources for the old process group as well as the records of the process group itself.
In the case of deletion, the operator will delete some or all of the resources for the process group and then create new objects with the same names.
Later sections will cover the details when these different strategies are used.

A process group is marked for replacement by setting the `removalTimestamp` on the process group.
This setting is used during both replacements and shrinks, and a replacement is modeled as a grow followed by a shrink.
Process groups that are marked for removal are not counted in the number of active process groups when doing a grow, so flagging a process group for removal with no other changes will cause a replacement process to be added.
Flagging a process group for removal when decreasing the desired process count will cause that process group specifically to be removed to accomplish that decrease in process count.
Decreasing the desired process count without marking anything for removal will cause the operator to choose process groups that should be removed to accomplish that decrease in process count.

In general, when we need to update a pod's spec we will do that by deleting and recreating the pod.
There are some changes that we will roll out by replacing the process group instead, such as changing a volume size.
There is also a flag in the cluster spec called `podUpdateStrategy` that will cause the operator to always roll out changes to Pod specs by replacement instead of deletion, either for all Pods or only for transaction system Pods.

The following changes can only be rolled out through replacement:

* Changing the process group ID prefix
* Changing the public IP source
* Changing the number of storage servers per pod
* Changing the node selector
* Changing any part of the PVC spec
* Increasing the resource requirements, when the `replaceInstancesWhenResourcesChange` flag is set.

The number of inflight replacements can be configured by setting `maxConcurrentReplacements`, per default the operator will replace all misconfigured process groups.
Depending on the cluster size this can require a quota that is has double the capacity of the actual required resources.

## Limiting Retained Process Groups

Excluded process groups stop consuming replacement concurrency slots before their Pods and PVCs are deleted.
If cleanup stalls, repeated replacements can therefore accumulate resources.
Set `automationOptions.maxSurplusProcessGroups` to limit new allocations per process class to the desired count plus an allowance:

```yaml
spec:
  automationOptions:
    maxSurplusProcessGroups:
      storage: 2
```

With a desired count of 10 storage groups, this configuration stops new storage allocations at 12 recorded groups.
Every group in `status.processGroups` counts, including pending allocations and groups marked for removal or fully excluded.
Capacity is released only when the group is retired from status; deleting its resources alone does not release capacity.
This is a strict limit on new allocations, including successors for failed or manually removed groups that are still awaiting exclusion.
An existing backlog, or reducing the desired count or allowance, can leave the recorded count above the limit; further allocations then wait for normal retirement.
Omitted classes retain the existing behavior.
An allowance of zero permits no surplus, so planned and automatic replacements at the desired count cannot proceed.
The CRD rejects unknown process-class keys and zero allowances in either of these configurations:

* The desired fault tolerance is zero, such as with `single` redundancy. A manual removal at the desired count needs a successor before exclusion can proceed, so zero would prevent both allocation and exclusion indefinitely.
* The Pod update strategy replaces that class: every class with `Replace`, or every supported class except `storage` with the default `ReplaceTransactionSystem`. Pod-spec rollouts would otherwise stall indefinitely because the operator cannot fall back to deleting these Pods.

Use a positive allowance or omit the class limit in these configurations.
With nonzero fault tolerance, zero is allowed for storage under the default strategy, or for any supported class under `Delete`.
Even then, changes that require replacement, such as PVC or node-selector changes, stall indefinitely at the desired count until capacity is made available.
The operator also validates these rules during reconciliation as a fallback for clusters using an older CRD.

The limit applies to planned and automatic replacements, which reserve capacity for their successors, and to new process-group allocations.
Manual removal requests still mark their groups for removal, but their successor allocations obey the same cap.
Existing replacement concurrency limits and deletion safeguards continue to apply.
This setting bounds recorded group allocations within one cluster; it does not coordinate shared quotas, limit storage bytes, or remove an existing backlog.
Resources missing from status are outside the count unless the operator rediscovers their groups.

This is an optional tradeoff: a full cap can block recovery indefinitely while groups wait for cleanup or status retirement.
The operator continues retrying and running later cleanup steps, but does not bypass their safety checks.

For example, with four desired storage groups and zero surplus, manually removing a failed group does not permit a fifth allocation.
Cleanup may exclude the missing group but retain its resources while the database has degraded redundancy.
If restoring redundancy requires a successor, cleanup waits for recovery while allocation waits for status retirement.
A positive allowance reduces this risk but does not guarantee recovery from every failure pattern.

Look for log entries with `limitReason=surplus`, which identify allocation or replacement admission blocked by the cap.
Inspect the reported process class and counts, the groups marked for removal in `status.processGroups`, their Pods and PVCs, and the operator logs for blocked exclusion or deletion.
In particular, `Removals cannot proceed because cluster has degraded fault tolerance` indicates that deletion is waiting for database recovery.
Restore failed capacity or resolve the cleanup blocker to make progress within the configured cap.
If additional resources are available, an operator can explicitly increase the allowance or remove the class entry; the controller never grants that exception automatically.

Small allowances can split a transaction-system rollout into multiple exclusion waves because each successor slot can only be reused after its predecessor retires from status.
This can cause more transaction-system recoveries and a longer rollout than replacing the whole transaction system together.
The exact number of recoveries depends on active roles, readiness, concurrency limits, and cleanup timing; it is not determined by the allowance alone.

See the [automation options reference](../cluster_spec.md#foundationdbclusterautomationoptions) for the configuration fields.

## Using The Maintenance Mode

The FoundationDB Kubernetes operator supports to make use of the [maintenance mode](https://github.com/apple/foundationdb/wiki/Maintenance-mode) in FoundationDB.
Using the maintenance mode in FoundationDB will reduce the data distribution and disruption when Storage Pods must be updated.
The following addition to the `FoundationDBCluster` resource will enable the maintenance mode for this cluster:

```yaml
spec:
    automationOptions:
      maintenanceModeOptions:
        UseMaintenanceModeChecker: true
```

Only Pods that are updated (deleted and recreated) will be considered during the maintenance mode.
For more information about the implementation of the maintenance mode read the [operations guide](./operations.md#maintenance).

## Automatic Replacements for ProcessGroups in Undesired State

The operator has an option to automatically replace pods that are in a bad state.
This behavior is disabled by default, but you can enable it by setting the field `automationOptions.replacements.enabled` in the cluster spec.
This will replace any pods that meet the following criteria:

* The process group has a condition that is eligible for replacement, and has been in that condition for 7200 seconds. This time window is configurable through `automationOptions.replacements.failureDetectionTimeSeconds`.
* The number of process groups that are marked for removal and not fully excluded, counting the process group that is being evaluated for replacement, is less than or equal to 1. This limit is configurable through `automationOptions.replacements.maxConcurrentReplacements`.

The following conditions are currently eligible for replacement:

* `MissingProcesses`: This indicates that a process is not reporting to the database.
* `PodFailing`: This indicates that one of the containers is not ready.
* `MissingPod`: This indicates a process group that doesn't have a Pod assigned.
* `MissingPVC`: This indicates that a process group that doesn't have a PVC assigned.
* `MissingService`: This indicates that a process group that doesn't have a Service assigned.
* `PodPending`: This indicates that a process group where the Pod is in a pending state.
* `NodeTaintReplacing`: This indicates a process group where the Pod has been running on a tainted Node for at least the configured duration. If a ProcessGroup has the `NodeTaintReplacing` condition, the replacement cannot be stopped, even after the Node taint was removed.
* `ProcessIsMarkedAsExcluded`: This indicates a process group where at least one process is excluded. If the process group is not marked for removal, the operator will replace this process group to make sure the cluster runs at the right capacity.

Process groups that are set into the crash loop state with the `Buggify` setting won't be replaced by the operator.
If the `cluster.Spec.Buggify.EmptyMonitorConf` setting is active the operator won't replace any process groups.

## Automatic Replacements for ProcessGroups on Tainted Nodes

The operator has an option to automatically replace ProcessGroups where the associated Pod is running on a tainted Node.
This feature is disabled by default, but can be enabled by setting `automationOptions.replacements.taintReplacementOptions`.

Each option accepts a `processClasses` list; an omitted or empty list applies to all process classes. For each ProcessGroup, the operator filters options by process class, then prefers an exact taint key match over a wildcard (`"*"`) match.

We use three examples below to illustrate how to set up the feature.

## Automatic Replacement of Pods with SecurityContext changes

Changes in SecurityContext - file ownership ones specifically - can cause problems where FDB is not able to use (read or write) the
files.  This can potentially lead to an outage and unavailability of the cluster.  If the Operator command line parameter `--replace-on-security-context-change`
is set to `true`, the Operator can automatically replace pods which have changes to any of the following fields:
`FSGroup`, `FSGroupChangePolicy`, `RunAsGroup`, `RunAsUser`.

### Example Setup 1

The following YAML setup lets the operator detect Pods running on Nodes with taint key `example.com/maintenance`, set the ProcessGroup' condition to `NodeTaintReplacing`, if their Nodes have been tainted for 3600 seconds, and replace the Pods after 1800 seconds.

```yaml
spec:
    automationOptions:
      replacements:
        taintReplacementOptions:
        - key: example.com/maintenance
          durationInSeconds: 3600
        taintReplacementTimeSeconds: 1800
        enabled: true
```

Add `processClasses: [stateless]` to the taint replacement option above to limit it to stateless ProcessGroups.

If there are multiple Pods on tainted Nodes, the operator will simultaneously replace at most `automationOptions.replacements.maxConcurrentReplacements` Pods.

### Example Setup 2

We can enable the taint feature on all taint keys except one taint key with the following  configuration:

```yaml
spec:
    automationOptions:
      replacements:
        taintReplacementOptions:
        - key: "*"
          durationInSeconds: 3600
        - key: example.com/taint-key-to-ignore
          durationInSeconds: 9223372036854775807
        enabled: true
```

The operator will detect and mark all Pods on tainted Nodes with `NodeTaintDetected` condition. But the operator will ignore the taint key `example.com/taint-key-to-ignore` when it adds `NodeTaintReplacing` condition to Pods, because the key's `DurationInSeconds` is set to max of int64. For example, if a Node has only the taint key `example.com/taint-key-to-ignore`, its Pods will only be marked with  `NodeTaintDetected` condition. When the Node has another taint key, say `example.com/any-other-key`, its Pods will be added `NodeTaintReplacing` condition when the other taint key has been on the Node for 3600 seconds.

### Example Setup 3

We can disable the taint feature by resetting `automationOptions.replacements.taintReplacementOptions = {}`. The following example YAML config deletes the `taintReplacementOptions` section.

```yaml
spec:
    automationOptions:
      replacements:
        enabled: true
```

## Exclusion strategy of the Operator

The [Technical Design: Exclude Processes](technical_design.md#excludeprocesses) has more details on the steps and saftey checks performed by the operator before excluding processes.

## Deletion mode

The operator supports different deletion modes (`All`, `Zone`, `ProcessGroup`).
The default deletion mode is `Zone`.

* `All` will delete all pods at once.
* `Zone` deletes all Pods in fault domain at once.
* `ProcessGroup` delete one Pod at a time.

Depending on your requirements and the underlying Kubernetes cluster you might choose a different deletion mode than the default.

## Limit Zones (fault domains) with Unavailable Pods

The operator allows to limit the number of zones with unavailable pods during deletions.
This is configurable through `maxZonesWithUnavailablePods` in the cluster spec.
Which is disabled by default. When enabled the operator will wait before deleting pods if the number of zones with unavailable pods is higher than the configured value and the pods to update do not belong to any of the zones with unavailable pods. This is useful to avoid deleting too many pods from different zones at once when recreating pods is not fast enough.

## Next

You can continue on to the [next section](fault_domains.md) or go back to the [table of contents](index.md).
