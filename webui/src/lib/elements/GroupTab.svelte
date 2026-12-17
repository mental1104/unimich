<script lang="ts">
  interface Props {
    filters: string[];
    labels?: string[];
    selected: string;
    label: string;
    onSelect: (selected: string) => void;
  }

  const { filters, selected, label, labels, onSelect }: Props = $props();

  const id = $props.id();
</script>

<fieldset class="section-tabs h-full">
  <legend class="sr-only">{label}</legend>
  {#each filters as filter, index (`${id}-${index}`)}
    <div class="h-full">
      <input
        type="radio"
        name={id}
        id="{id}-{index}"
        class="peer sr-only"
        value={filter}
        checked={filter === selected}
        onchange={() => onSelect(filter)}
      />
      <label for="{id}-{index}" class="section-tab h-full">
        {labels?.[index] ?? filter}
      </label>
    </div>
  {/each}
</fieldset>
