-- STL (NB-07 of the apparel plugin design): a charge may pay for what the company supplies to the factory itself. In the order
-- result it takes the place of what the costing expected of that cost.
ALTER TABLE brant_stl.charge DROP CONSTRAINT charge_cost_component_check;
ALTER TABLE brant_stl.charge ADD CONSTRAINT charge_cost_component_check
    CHECK (cost_component IN ('pre_carriage', 'export_clearance', 'main_carriage', 'insurance', 'supplied_material', 'other'));
