-- Who wrote each acceptance criterion: '' the human, 'factory' a fixed
-- criterion, 'ticket_writer' the idea chat. The idea chat rewrites only its
-- own criteria on the initializer card and keeps the human's.
ALTER TABLE acceptance_criteria ADD COLUMN source TEXT NOT NULL DEFAULT '';
